#!/usr/bin/python3 -I
"""Publish one completed browser download into the fixed shared workspace."""
import errno
import fcntl
import json
import os
import pwd
import re
import secrets
import socket
import stat
import subprocess
import sys
import unicodedata
import zipfile

_MAX_ZIP_ENTRIES = 10000
_ODF_MIMETYPES = {
    b'application/epub+zip': '.epub',
    b'application/vnd.oasis.opendocument.text': '.odt',
    b'application/vnd.oasis.opendocument.spreadsheet': '.ods',
    b'application/vnd.oasis.opendocument.presentation': '.odp',
}


_WINDOWS_RESERVED = frozenset(
    {'CON', 'PRN', 'AUX', 'NUL'}
    | {f'COM{i}' for i in range(1, 10)}
    | {f'LPT{i}' for i in range(1, 10)}
)
_BIDI_CONTROLS = frozenset(
    {'\u061c', '\u200e', '\u200f'}
    | {chr(cp) for cp in range(0x202a, 0x202f)}
    | {chr(cp) for cp in range(0x2066, 0x206a)}
)


def _is_valid_filename(name):
    if (not isinstance(name, str) or not name or name in ('.', '..')
            or len(name.encode('utf-8')) > 255):
        return False
    if name.endswith('.') or name.endswith(' '):
        return False
    if re.search(r'[/\\:<>|"?*\x00-\x1f\x7f-\x9f]', name):
        return False
    for ch in name:
        if ch in _BIDI_CONTROLS or unicodedata.category(ch) == 'Cc':
            return False
    stem = name.split('.', 1)[0].rstrip(' ').upper()
    if stem in _WINDOWS_RESERVED:
        return False
    return True


def storable_name(name):
    """Fit a browser's suggested name to the shared folder before it is checked.

    Trailing dots and spaces and an excessive length are common in ordinary
    page downloads and hide nothing once removed. Disguising or reserved names
    are left as they are, for checked_download to refuse.
    """
    if any(ch in _BIDI_CONTROLS for ch in name):
        return name  # Never cut the disguise out of a name and save it anyway.
    name = name.rstrip('. ')
    encoded = name.encode('utf-8', 'surrogatepass')
    if len(encoded) <= 255:
        return name
    stem, extension = os.path.splitext(name)
    suffix = extension.encode('utf-8', 'surrogatepass')
    # A long "extension" is part of the text, not a file type. Leave room for
    # " (999)" as _append_extension does.
    if len(suffix) > 32:
        stem, extension, suffix = name, '', b''
    kept = stem.encode('utf-8', 'surrogatepass')[:249 - len(suffix)]
    return kept.decode('utf-8', 'ignore').rstrip('. ') + extension


def checked_download(source_name, name):
    if not re.fullmatch(r'[a-fA-F0-9]{8}(?:-[a-fA-F0-9]{4}){3}-[a-fA-F0-9]{12}', source_name):
        raise ValueError('下载标识无效')
    if not _is_valid_filename(name):
        raise ValueError('下载文件名无效')


# Pages often name downloads without a suffix (e.g. AI image exports); hosts
# then cannot open them. Only such names get a suffix, from the file header.
SIGNATURES = (
    (rb'\x89PNG\r\n\x1a\n', '.png'),
    (rb'\xff\xd8\xff', '.jpg'),
    (rb'GIF8[79]a', '.gif'),
    (rb'RIFF.{4}WEBP', '.webp'),
    (rb'%PDF-', '.pdf'),
    (rb'PK\x03\x04', '.zip'),
    (rb'MThd', '.mid'),
    (rb'(?:\xef\xbb\xbf)?\s*(?:<\?xml[^>]*>\s*)?(?:<!--.*?-->\s*|<!DOCTYPE[^>]*>\s*)*<svg[\s>]', '.svg'),
)


def _ftyp_extension(head):
    if len(head) < 12 or head[4:8] != b'ftyp':
        return ''
    box_size = int.from_bytes(head[0:4], 'big')
    if box_size < 12:
        return ''
    limit = min(len(head), box_size, 128)
    brands = [head[8:12]]
    for offset in range(16, limit - 3, 4):
        brands.append(head[offset:offset + 4])
    for brand in brands:
        if brand in (b'avif', b'avis'):
            return '.avif'
        if brand in (b'heic', b'heix', b'hevc', b'hevx'):
            return '.heic'
    if brands[0] in (b'mif1', b'msf1'):
        return '.heic'
    if brands[0] in (b'M4A ', b'M4B '):
        return '.m4a'
    if brands[0] == b'qt  ':
        return '.mov'
    for brand in brands:
        if brand in (b'isom', b'iso2', b'mp41', b'mp42', b'avc1', b'dash', b'M4V '):
            return '.mp4'
    return ''


def _zip_extension(directory_fd, filename):
    """Distinguish OOXML / EPUB / ODF containers from plain ZIP without decompression."""
    if directory_fd is None or not filename:
        return '.zip'
    fd = None
    try:
        fd = os.open(filename, os.O_RDONLY | os.O_NOFOLLOW, dir_fd=directory_fd)
        with os.fdopen(fd, 'rb') as stream:
            fd = None
            with zipfile.ZipFile(stream, 'r') as archive:
                infos = archive.infolist()
                if len(infos) > _MAX_ZIP_ENTRIES:
                    return '.zip'
                names = {info.filename for info in infos}
                if 'mimetype' in names:
                    mime_info = archive.getinfo('mimetype')
                    if mime_info.compress_type == zipfile.ZIP_STORED and mime_info.file_size <= 128:
                        raw_mime = archive.read(mime_info).strip()
                        if raw_mime in _ODF_MIMETYPES:
                            return _ODF_MIMETYPES[raw_mime]
                if '[Content_Types].xml' in names:
                    if any(entry.startswith('word/') for entry in names):
                        return '.docx'
                    if any(entry.startswith('xl/') for entry in names):
                        return '.xlsx'
                    if any(entry.startswith('ppt/') for entry in names):
                        return '.pptx'
    except Exception:
        return '.zip'
    finally:
        if fd is not None:
            os.close(fd)
    return '.zip'


def _append_extension(name, extension):
    stem = name.rstrip('.')
    if not stem:
        return name
    # Leave room for up to " (999)" (6 bytes) deduplication within the 255-byte
    # filename limit on ext4/APFS/NTFS.
    max_stem_bytes = 249 - len(extension.encode('utf-8'))
    if max_stem_bytes <= 0:
        return name
    encoded = stem.encode('utf-8')
    if len(encoded) > max_stem_bytes:
        stem = encoded[:max_stem_bytes].decode('utf-8', errors='ignore').rstrip('.')
        if not stem:
            return name
    return stem + extension


def with_extension(name, head, directory_fd=None, filename=None):
    # Preserve any non-empty suffix verbatim (including names like "Report v1.2"
    # or "data.001"). Only bare names or trailing-dot names like "image." get an
    # inferred extension.
    _, existing = os.path.splitext(name)
    if existing and existing != '.':
        return name
    extension = _ftyp_extension(head)
    if not extension:
        for pattern, candidate in SIGNATURES:
            if re.match(pattern, head, re.S):
                extension = _zip_extension(directory_fd, filename) if candidate == '.zip' else candidate
                break
    return _append_extension(name, extension) if extension else name


def copy_to_workspace(source, size, workspace, name):
    """Run as the coding user; final names only become visible after fsync."""
    parent = os.open(workspace, os.O_RDONLY | os.O_DIRECTORY | os.O_NOFOLLOW)
    destination = None
    published = None
    temporary = '.download-' + secrets.token_hex(12) + '.part'
    try:
        try:
            os.mkdir('Downloads', mode=0o755, dir_fd=parent)
        except FileExistsError:
            pass
        destination = os.open('Downloads', os.O_RDONLY | os.O_DIRECTORY | os.O_NOFOLLOW, dir_fd=parent)
        output = os.open(temporary, os.O_WRONLY | os.O_CREAT | os.O_EXCL | os.O_NOFOLLOW, 0o600, dir_fd=destination)
        with os.fdopen(output, 'wb') as dst:
            remaining = size
            head = b''
            while remaining:
                chunk = os.read(source, min(remaining, 1024 * 1024))
                if not chunk:
                    raise OSError(errno.EIO, '下载源文件在保存过程中发生变化')
                if len(head) < 512:
                    head += chunk[:512 - len(head)]
                dst.write(chunk)
                remaining -= len(chunk)
            dst.flush()
            if os.fstat(source).st_size != size or os.read(source, 1):
                raise OSError(errno.EIO, '下载源文件在保存过程中发生变化')
            os.fchmod(dst.fileno(), 0o644)
            os.fsync(dst.fileno())
            name = with_extension(name, head, destination, temporary)
            root, extension = os.path.splitext(name)
            # Names may arrive up to 1024 chars; the filesystem caps one
            # component at 255 bytes, so an untruncated long name failed
            # ENAMETOOLONG on every retry. Truncate root (UTF-8 safe),
            # leaving room for the " (999)" collision suffix.
            if len(extension.encode('utf-8', 'surrogateescape')) > 32:
                # Not a real extension: cap it too, else budget goes
                # negative and the name stays ENAMETOOLONG forever.
                root, extension = name, ''
            budget = 249 - len(extension.encode('utf-8', 'surrogateescape'))
            encoded = root.encode('utf-8', 'surrogateescape')
            if len(encoded) > budget:
                root = encoded[:max(budget, 1)].decode('utf-8', 'ignore') or 'download'
                name = root + extension
            for number in range(1000):
                candidate = name if number == 0 else f'{root} ({number}){extension}'
                try:
                    # The complete file is published without replacing any entry.
                    os.link(temporary, candidate, src_dir_fd=destination, dst_dir_fd=destination, follow_symlinks=False)
                    published = {'ok': True, 'path': os.path.join(workspace, 'Downloads', candidate), 'name': candidate, 'bytes': size}
                    return published
                except FileExistsError:
                    continue
            raise OSError(errno.EEXIST, '同名文件过多，请整理 Downloads 后重试')
    finally:
        if destination is not None:
            try:
                os.unlink(temporary, dir_fd=destination)
            except FileNotFoundError:
                pass
            except OSError:
                if published is None:
                    raise
                published['warning'] = '文件已保存到本机；共享目录中的临时文件暂时无法清理。'
            finally:
                os.close(destination)
        os.close(parent)


def remove_source_if_unchanged(directory, name, expected):
    """Do not remove a replacement created after the source was opened."""
    try:
        current = os.stat(name, dir_fd=directory, follow_symlinks=False)
    except FileNotFoundError:
        return True
    identity = lambda st: (st.st_dev, st.st_ino, st.st_uid, st.st_size, st.st_mtime_ns)
    if not stat.S_ISREG(current.st_mode) or identity(current) != identity(expected):
        return False
    os.unlink(name, dir_fd=directory)
    return True


def error_message(error):
    if isinstance(error, ValueError):
        return str(error)
    if isinstance(error, OSError):
        if error.errno == errno.ENAMETOOLONG:
            return '文件名过长，文件尚未保存到本机。'
        if error.errno == errno.ENOSPC:
            return '空间不足，文件尚未保存到本机。清理空间后可重试。'
        if error.errno in (errno.EACCES, errno.EPERM, errno.EROFS):
            return '无法写入共享下载目录。检查目录权限和共享连接后可重试。'
        if error.errno in (errno.ELOOP, errno.ENOTDIR):
            return '下载目录包含符号链接或已不再是目录，请修复后重试。'
        if error.errno == errno.ENOENT:
            return '下载源文件或共享目录不可用，请检查后重试。'
    return '文件尚未保存到本机。检查共享连接和可用空间后可重试。'


def check_source(source, browser_uid):
    info = os.fstat(source)
    if (not stat.S_ISREG(info.st_mode) or info.st_uid != browser_uid
            or fcntl.fcntl(source, fcntl.F_GETFL) & os.O_ACCMODE != os.O_RDONLY):
        raise ValueError('下载源文件无效')
    return info


def publish(channel, browser_uid, workspace):
    # Accept only a single already-open file. Neither a browser path nor a
    # caller-selected workspace is ever opened under the work account.
    channel.settimeout(5)
    message, files, flags, _ = socket.recv_fds(channel, 512, 1)
    try:
        if len(files) != 1 or flags & (socket.MSG_TRUNC | socket.MSG_CTRUNC):
            raise ValueError('下载文件请求无效')
        source_name, _, name = message.decode('utf-8').partition('\0')
        checked_download(source_name, name)
        info = check_source(files[0], browser_uid)
        return copy_to_workspace(files[0], info.st_size, workspace, name)
    finally:
        for fd in files:
            os.close(fd)


def request_publish(source, source_name, name, user):
    # Pass a read-only descriptor over stdin. The work account cannot browse
    # the staging directory, and the browser cannot write the workspace.
    sender, receiver = socket.socketpair(socket.AF_UNIX, socket.SOCK_DGRAM)
    with sender, receiver:
        message = (source_name + '\0' + name).encode('utf-8')
        socket.send_fds(sender, [message], [source])
        process = subprocess.run(
            ['/usr/bin/sudo', '-n', '-u', user.pw_name, '--',
             '/usr/local/libexec/save-download', '--publish'],
            stdin=receiver, stdout=subprocess.PIPE, check=False)
    if not process.stdout or len(process.stdout) > 16384:
        raise ValueError('下载保存结果无效')
    result = json.loads(process.stdout)
    if process.returncode != 0 or not result.get('ok'):
        raise ValueError(result.get('error', '下载保存未完成'))
    return result


def main():
    user = pwd.getpwnam('cage')
    browser_uid = pwd.getpwnam('cage-browser').pw_uid
    if os.geteuid() == 0 or browser_uid == user.pw_uid:
        raise ValueError('下载账户无效')
    if sys.argv[1:] == ['--publish']:
        if os.geteuid() != user.pw_uid:
            raise ValueError('下载保存账户无效')
        with open('/etc/workbench/desktop-downloads.json') as config:
            workspace = json.load(config)['workspace']
        with socket.socket(fileno=os.dup(0)) as channel:
            result = publish(channel, browser_uid, workspace)
        print(json.dumps(result, ensure_ascii=False))
        return 0

    if os.geteuid() != browser_uid:
        raise ValueError('下载源账户无效')
    source_name, name = sys.argv[1:] if len(sys.argv) == 3 else ('', '')
    name = storable_name(name)
    checked_download(source_name, name)
    directory = os.open('/home/cage-browser/Downloads', os.O_RDONLY | os.O_DIRECTORY | os.O_NOFOLLOW)
    source = None
    try:
        if os.fstat(directory).st_uid != browser_uid:
            raise ValueError('下载目录所有者无效')
        source = os.open(source_name, os.O_RDONLY | os.O_NOFOLLOW | os.O_NONBLOCK, dir_fd=directory)
        source_stat = check_source(source, browser_uid)
        result = request_publish(source, source_name, name, user)
        try:
            cleaned = remove_source_if_unchanged(directory, source_name, source_stat)
        except OSError:
            cleaned = False
        if not cleaned:
            result['warning'] = '文件已保存到本机；客机中的下载源文件发生变化或暂时无法清理。'
        print(json.dumps(result, ensure_ascii=False))
        return 0
    finally:
        if source is not None:
            os.close(source)
        os.close(directory)


if __name__ == '__main__':
    try:
        sys.exit(main())
    except Exception as error:
        print(json.dumps({'ok': False, 'error': error_message(error)}, ensure_ascii=False))
        sys.exit(1)
