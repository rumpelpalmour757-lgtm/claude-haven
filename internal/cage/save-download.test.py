import contextlib
import errno
import importlib.util
import io
import json
import os
from pathlib import Path
import socket
import subprocess
import tempfile
import sys
import unittest
from unittest import mock
import zipfile

sys.dont_write_bytecode = True

spec = importlib.util.spec_from_file_location('save_download', Path(__file__).with_name('save-download.py'))
helper = importlib.util.module_from_spec(spec)
spec.loader.exec_module(helper)


class DownloadSaveTests(unittest.TestCase):
    def setUp(self):
        self.temp = tempfile.TemporaryDirectory(prefix='cage-download-test-')
        self.addCleanup(self.temp.cleanup)
        self.root = Path(self.temp.name)
        self.source = self.root / 'source'
        self.source.write_bytes(b'complete download\x00data')
        self.workspace = self.root / 'workspace'
        self.workspace.mkdir()

    def copy(self, name='report.txt'):
        fd = os.open(self.source, os.O_RDONLY | os.O_NOFOLLOW)
        try:
            return helper.copy_to_workspace(fd, self.source.stat().st_size, str(self.workspace), name)
        finally:
            os.close(fd)

    def test_atomic_publish_does_not_overwrite_existing_file_or_symlink(self):
        destination = self.workspace / 'Downloads'
        destination.mkdir()
        (destination / 'report.txt').write_text('original')
        (destination / 'report (1).txt').symlink_to(self.source)
        result = self.copy()
        self.assertEqual(Path(result['path']).name, 'report (2).txt')
        self.assertEqual(Path(result['path']).read_bytes(), self.source.read_bytes())
        self.assertEqual((destination / 'report.txt').read_text(), 'original')
        self.assertTrue((destination / 'report (1).txt').is_symlink())
        self.assertFalse(list(destination.glob('.cage-download-*')))

    def test_name_without_extension_gets_one_from_file_header(self):
        samples = {
            'clock_neon_ink_banana': (b'\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR', 'clock_neon_ink_banana.png'),
            'Gemini_Generated_Image_pmgu': (b'\xff\xd8\xff\xe0\x00\x10JFIF', 'Gemini_Generated_Image_pmgu.jpg'),
            'sticker': (b'RIFF\x24\x00\x00\x00WEBPVP8 ', 'sticker.webp'),
            'melody': (b'MThd\x00\x00\x00\x06', 'melody.mid'),
            'logo': (b'\xef\xbb\xbf<?xml version="1.0"?>\n<!-- export -->\n<svg xmlns="http://www.w3.org/2000/svg"/>', 'logo.svg'),
            'notes': (b'plain text without a signature', 'notes'),
        }
        for name, (data, expected) in samples.items():
            with self.subTest(name=name):
                self.source.write_bytes(data)
                result = self.copy(name)
                self.assertEqual(result['name'], expected)
                self.assertEqual(Path(result['path']), self.workspace / 'Downloads' / expected)
                self.assertEqual(Path(result['path']).read_bytes(), data)

    def _make_zip(self, entries):
        buf = io.BytesIO()
        with zipfile.ZipFile(buf, 'w') as zf:
            for entry_name, content, compress in entries:
                zf.writestr(zipfile.ZipInfo(entry_name), content, compress_type=compress)
        return buf.getvalue()

    def test_existing_extension_is_kept_even_when_header_differs(self):
        self.source.write_bytes(b'\x89PNG\r\n\x1a\n')
        for name in ('photo.jpeg', 'Report v1.2', 'data.001'):
            with self.subTest(name=name):
                self.assertEqual(self.copy(name)['name'], name)

    def test_ftyp_containers_trailing_dot_and_long_utf8_names(self):
        samples = [
            ('avif_from_mif1', b'\x00\x00\x00\x1cftypmif1\x00\x00\x00\x00mif1avif', 'avif_from_mif1.avif'),
            ('heic_photo', b'\x00\x00\x00\x18ftypheic\x00\x00\x00\x00mif1', 'heic_photo.heic'),
            ('clip', b'\x00\x00\x00\x18ftypisom\x00\x00\x02\x00isommp41', 'clip.mp4'),
            ('audio', b'\x00\x00\x00\x18ftypM4A \x00\x00\x00\x00M4A ', 'audio.m4a'),
            ('movie', b'\x00\x00\x00\x18ftypqt  \x00\x00\x00\x00qt  ', 'movie.mov'),
            ('trailing_dot.', b'\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR', 'trailing_dot.png'),
        ]
        for name, data, expected in samples:
            with self.subTest(name=name):
                self.source.write_bytes(data)
                result = self.copy(name)
                self.assertEqual(result['name'], expected)
                self.assertEqual(Path(result['path']).read_bytes(), data)

        payload = b'\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR'
        self.source.write_bytes(payload)
        long_name = '图' * 85  # 255 UTF-8 bytes
        first = self.copy(long_name)
        second = self.copy(long_name)
        self.assertTrue(first['name'].endswith('.png'))
        self.assertTrue(second['name'].endswith(' (1).png'))
        self.assertLessEqual(len(first['name'].encode('utf-8')), 255)
        self.assertLessEqual(len(second['name'].encode('utf-8')), 255)
        self.assertEqual(Path(second['path']).read_bytes(), payload)

    def test_overlong_extension_truncated(self):
        self.source.write_bytes(b'data')
        result = self.copy('a.' + 'x' * 300)
        self.assertLessEqual(len(result['name'].encode('utf-8')), 255)
        second = self.copy('a.' + 'x' * 300)
        self.assertLessEqual(len(second['name'].encode('utf-8')), 255)

    def test_zip_container_distinguishes_ooxml_epub_odf_and_plain_zip(self):
        cases = [
            ('doc_export', self._make_zip([('[Content_Types].xml', b'<Types/>', zipfile.ZIP_DEFLATED), ('word/document.xml', b'<w/>', zipfile.ZIP_DEFLATED)]), 'doc_export.docx'),
            ('sheet_export', self._make_zip([('[Content_Types].xml', b'<Types/>', zipfile.ZIP_DEFLATED), ('xl/workbook.xml', b'<x/>', zipfile.ZIP_DEFLATED)]), 'sheet_export.xlsx'),
            ('slides_export', self._make_zip([('[Content_Types].xml', b'<Types/>', zipfile.ZIP_DEFLATED), ('ppt/presentation.xml', b'<p/>', zipfile.ZIP_DEFLATED)]), 'slides_export.pptx'),
            ('book_export', self._make_zip([('mimetype', b'application/epub+zip', zipfile.ZIP_STORED), ('META-INF/container.xml', b'<c/>', zipfile.ZIP_DEFLATED)]), 'book_export.epub'),
            ('text_export', self._make_zip([('mimetype', b'application/vnd.oasis.opendocument.text', zipfile.ZIP_STORED)]), 'text_export.odt'),
            ('bundle_export', self._make_zip([('readme.txt', b'hello', zipfile.ZIP_DEFLATED)]), 'bundle_export.zip'),
        ]
        for raw_name, payload, expected in cases:
            with self.subTest(raw_name=raw_name):
                self.source.write_bytes(payload)
                result = self.copy(raw_name)
                self.assertEqual(result['name'], expected)
                self.assertEqual(Path(result['path']).name, expected)
                self.assertEqual(Path(result['path']).read_bytes(), payload)

    def test_added_extension_takes_part_in_duplicate_numbering(self):
        destination = self.workspace / 'Downloads'
        destination.mkdir()
        (destination / 'image.png').write_text('original')
        self.source.write_bytes(b'\x89PNG\r\n\x1a\n')
        result = self.copy('image')
        self.assertEqual(result['name'], 'image (1).png')
        self.assertEqual((destination / 'image.png').read_text(), 'original')

    def test_write_failure_keeps_source_and_publishes_no_partial_file(self):
        with mock.patch.object(helper.os, 'fsync', side_effect=OSError(errno.ENOSPC, 'full')):
            with self.assertRaises(OSError):
                self.copy()
        self.assertTrue(self.source.exists())
        self.assertEqual(list((self.workspace / 'Downloads').iterdir()), [])
        result = self.copy()
        self.assertEqual(Path(result['path']).read_bytes(), self.source.read_bytes())

    def test_symlink_download_directory_is_refused(self):
        outside = self.root / 'outside'
        outside.mkdir()
        (self.workspace / 'Downloads').symlink_to(outside, target_is_directory=True)
        with self.assertRaises(OSError):
            self.copy()
        self.assertEqual(list(outside.iterdir()), [])

    def test_cleanup_does_not_delete_replaced_source(self):
        directory = os.open(self.root, os.O_RDONLY | os.O_DIRECTORY)
        self.addCleanup(os.close, directory)
        original = self.source.stat()
        self.source.rename(self.root / 'original')
        self.source.write_text('replacement')
        self.assertFalse(helper.remove_source_if_unchanged(directory, 'source', original))
        self.assertEqual(self.source.read_text(), 'replacement')
        current = self.source.stat()
        self.assertTrue(helper.remove_source_if_unchanged(directory, 'source', current))
        self.assertFalse(self.source.exists())

    def test_only_fixed_guid_and_leaf_names_are_accepted(self):
        valid = '01234567-89ab-cdef-0123-456789abcdef'
        helper.checked_download(valid, '中文文件.txt')
        for name in (
            '../outside', '/absolute', '.', '..', 'bad\0name',
            'photo\u202Egnp.exe', 'CON', 'nul.txt', 'LPT1.exe', 'com9',
            'a.exe.', 'a.exe ', 'x<y>.txt', 'a|b.txt', 'a?b.txt', 'a*b.txt',
            'a"b.txt', 'bad\x7fname.txt', 'c1\x85name.txt',
        ):
            with self.assertRaises(ValueError, msg=f'expected rejection for {name!r}'):
                helper.checked_download(valid, name)
        with self.assertRaises(ValueError):
            helper.checked_download('../outside', 'report.txt')

    def test_browser_hands_only_a_readonly_file_to_fixed_publisher(self):
        # Exercise the descriptor handoff to a real unprivileged subprocess.
        # Substitute a local Python process for sudo in this test only.
        run = subprocess.run
        def invoke(command, **kwargs):
            self.assertEqual(command, ['/usr/bin/sudo', '-n', '-u', 'worker', '--',
                                       '/usr/local/libexec/save-download', '--publish'])
            program = """
import json, os, runpy, socket, sys
publisher = runpy.run_path(sys.argv[1])['publish']
with socket.socket(fileno=os.dup(0)) as channel:
    print(json.dumps(publisher(channel, os.getuid(), sys.argv[2])))
"""
            return run([sys.executable, '-I', '-c', program, helper.__file__, str(self.workspace)],
                       timeout=10, **kwargs)

        with self.source.open('rb') as source, mock.patch.object(helper.subprocess, 'run', invoke):
            result = helper.request_publish(source.fileno(), '01234567-89ab-cdef-0123-456789abcdef',
                                            '报告 1.txt', mock.Mock(pw_name='worker'))
        self.assertEqual(Path(result['path']), self.workspace / 'Downloads' / '报告 1.txt')
        self.assertEqual(Path(result['path']).read_bytes(), self.source.read_bytes())

    def test_publisher_rechecks_transfer_before_any_write(self):
        guid = '01234567-89ab-cdef-0123-456789abcdef'
        def reject(file, name, uid, count=1):
            tx, rx = socket.socketpair(socket.AF_UNIX, socket.SOCK_DGRAM)
            with tx, rx:
                socket.send_fds(tx, [(guid + '\0' + name).encode()], [file.fileno()] * count)
                with self.assertRaises(ValueError):
                    helper.publish(rx, uid, str(self.workspace))
            self.assertFalse((self.workspace / 'Downloads').exists())

        uid = os.getuid()
        with self.source.open('rb') as f:
            for name in ('../other', 'a\\b', 'foo:bar', 'control\n', '图' * 86, 'a' * 550):
                with self.subTest(name=name):
                    reject(f, name, uid)
            reject(f, 'file', uid + 1)
            reject(f, 'file', uid, count=2)
            reject(f, 'file', uid, count=0)
        with self.source.open('r+b') as f:
            reject(f, 'file', uid)
        with open(os.devnull, 'rb') as f:
            reject(f, 'file', os.fstat(f.fileno()).st_uid)

    def test_no_root_or_mismatched_roles(self):
        users = {'cage': mock.Mock(pw_uid=1001), 'cage-browser': mock.Mock(pw_uid=1002)}
        with mock.patch.object(helper.pwd, 'getpwnam', side_effect=users.get):
            for uid, args in [(0, ['--publish']), (1002, ['--publish']), (1001, ['other', 'file'])]:
                with self.subTest(uid=uid), mock.patch.object(helper.os, 'geteuid', return_value=uid), \
                        mock.patch.object(sys, 'argv', ['save-download', *args]):
                    with self.assertRaisesRegex(ValueError, '账户无效'):
                        helper.main()

    def run_browser_side(self, name, data):
        """Run main() as the browser account through publish(), without sudo."""
        guid = '01234567-89ab-cdef-0123-456789abcdef'
        staging = self.root / 'staging'
        staging.mkdir(exist_ok=True)
        (staging / guid).write_bytes(data)
        uid, real_open = os.getuid(), os.open
        users = {'cage': mock.Mock(pw_uid=uid + 1, pw_name='worker'), 'cage-browser': mock.Mock(pw_uid=uid)}

        def redirect(path, *args, **kwargs):
            return real_open(staging if path == '/home/cage-browser/Downloads' else path, *args, **kwargs)

        def handoff(source, source_name, shared_name, _user):
            sender, receiver = socket.socketpair(socket.AF_UNIX, socket.SOCK_DGRAM)
            with sender, receiver:
                socket.send_fds(sender, [(source_name + '\0' + shared_name).encode()], [source])
                return helper.publish(receiver, uid, str(self.workspace))

        output = io.StringIO()
        with mock.patch.object(helper.pwd, 'getpwnam', side_effect=users.get), \
                mock.patch.object(helper.os, 'geteuid', return_value=uid), \
                mock.patch.object(helper.os, 'open', redirect), \
                mock.patch.object(helper, 'request_publish', handoff), \
                mock.patch.object(sys, 'argv', ['save-download', guid, name]), \
                contextlib.redirect_stdout(output):
            self.assertEqual(helper.main(), 0)
        return json.loads(output.getvalue())['name']

    @unittest.skipIf(os.getuid() == 0, 'the publisher refuses to run as root')
    def test_ordinary_page_names_are_fitted_instead_of_refused(self):
        png = b'\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR'
        self.assertEqual(self.run_browser_side('image.', png), 'image.png')
        self.assertEqual(self.run_browser_side('report.pdf ', b'%PDF-1.7'), 'report.pdf')
        saved = self.run_browser_side('图' * 90, png)
        self.assertEqual(saved, '图' * 81 + '.png')
        saved = self.run_browser_side('图' * 90 + '.jpeg', png)
        self.assertEqual(saved, '图' * 81 + '.jpeg')
        self.assertEqual((self.workspace / 'Downloads' / saved).read_bytes(), png)

    @unittest.skipIf(os.getuid() == 0, 'the publisher refuses to run as root')
    def test_fitting_a_name_never_admits_a_disguised_one(self):
        for name in ('photo\u202egnp.exe.', '图' * 90 + '\u202egnp.exe', 'CON.', 'nul .', '...', '../outside.', 'a:b.'):
            with self.subTest(name=name), self.assertRaisesRegex(ValueError, '下载文件名无效'):
                self.run_browser_side(name, b'x')
        self.assertFalse((self.workspace / 'Downloads').exists())

    def test_cleanup_keeps_source_modified_after_copy(self):
        directory = os.open(self.root, os.O_RDONLY | os.O_DIRECTORY)
        self.addCleanup(os.close, directory)
        original = self.source.stat()
        with self.source.open('ab') as changed:
            changed.write(b'new bytes')
        self.assertFalse(helper.remove_source_if_unchanged(directory, 'source', original))
        self.assertTrue(self.source.read_bytes().endswith(b'new bytes'))

    def test_growing_source_during_copy_is_refused_without_publishing(self):
        fd = os.open(self.source, os.O_RDONLY | os.O_NOFOLLOW)
        self.addCleanup(os.close, fd)
        initial_size = self.source.stat().st_size
        real_read = helper.os.read
        appended = False

        def growing_read(read_fd, count):
            nonlocal appended
            data = real_read(read_fd, count)
            if not appended and read_fd == fd:
                appended = True
                with self.source.open('ab') as writer:
                    writer.write(b'more-video-frames')
            return data

        with mock.patch.object(helper.os, 'read', side_effect=growing_read):
            with self.assertRaises(OSError):
                helper.copy_to_workspace(fd, initial_size, str(self.workspace), 'video.mp4')
        self.assertEqual(list((self.workspace / 'Downloads').iterdir()), [])


if __name__ == '__main__':
    unittest.main()
