"""Extract a user-selected extension ZIP into a newly created staging directory."""
import json
import pathlib
import stat
import re
import sys
import zipfile

MAX_FILES = 3000
MAX_FILE_BYTES = 32 * 1024 * 1024
MAX_TOTAL_BYTES = 128 * 1024 * 1024

archive, destination = map(pathlib.Path, sys.argv[1:])
destination_root = destination.resolve()
with zipfile.ZipFile(archive) as source:
    entries = source.infolist()
    if len(entries) > MAX_FILES or sum(item.file_size for item in entries) > MAX_TOTAL_BYTES:
        raise ValueError('扩展解压后不能超过 128 MB 或 3000 个文件')
    total_extracted = 0
    for item in entries:
        if not item.filename or '\\' in item.filename or '\x00' in item.filename:
            raise ValueError('扩展包包含不安全的文件路径')
        path = pathlib.PurePosixPath(item.filename)
        if path.is_absolute() or '..' in path.parts or (path.parts and ':' in path.parts[0]):
            raise ValueError('扩展包包含不安全的文件路径')
        if stat.S_ISLNK(item.external_attr >> 16) or item.flag_bits & 1:
            raise ValueError('扩展包不能包含符号链接或加密文件')
        if item.file_size > MAX_FILE_BYTES:
            raise ValueError('扩展包中的单个文件不能超过 32 MB')
        if not path.parts:
            if item.is_dir():
                continue
            raise ValueError('扩展包包含不安全的文件路径')
        target = (destination_root.joinpath(*path.parts)).resolve()
        if target != destination_root and destination_root not in target.parents:
            raise ValueError('扩展包包含不安全的文件路径')
        if item.is_dir():
            target.mkdir(parents=True, exist_ok=True)
            continue
        target.parent.mkdir(parents=True, exist_ok=True)
        file_written = 0
        # Stream actual decompressed bytes to defeat forged ZIP central-directory sizes.
        with source.open(item, 'r') as src, target.open('wb') as dst:
            while True:
                chunk = src.read(65536)
                if not chunk:
                    break
                file_written += len(chunk)
                total_extracted += len(chunk)
                if file_written > MAX_FILE_BYTES:
                    raise ValueError('扩展包中的单个文件不能超过 32 MB')
                if total_extracted > MAX_TOTAL_BYTES:
                    raise ValueError('扩展解压后不能超过 128 MB 或 3000 个文件')
                dst.write(chunk)
manifest_path = destination / 'manifest.json'
if not manifest_path.is_file():
    candidates = list(destination.glob('*/manifest.json'))
    if len(candidates) != 1:
        raise ValueError('扩展包需要在根目录或单层文件夹内包含 manifest.json')
    manifest_path = candidates[0]
if manifest_path.stat().st_size > 1024 * 1024:
    raise ValueError('扩展配置过大')
manifest = json.loads(manifest_path.read_text(encoding='utf-8-sig'))
if not isinstance(manifest, dict):
    raise ValueError('扩展配置格式无效')
if re.fullmatch(r'[A-Za-z0-9_-]{1,32}', str(manifest.get('default_locale', ''))):
    messages_path = manifest_path.parent / '_locales' / manifest['default_locale'] / 'messages.json'
    if messages_path.is_file() and messages_path.stat().st_size < 1024 * 1024:
        messages = json.loads(messages_path.read_text(encoding='utf-8-sig'))
        if isinstance(messages, dict):
            for field in ('name', 'description'):
                value = manifest.get(field, '')
                if isinstance(value, str) and value.startswith('__MSG_') and value.endswith('__'):
                    entry = messages.get(value[6:-2])
                    if isinstance(entry, dict) and isinstance(entry.get('message'), str):
                        manifest[field] = entry['message']
if manifest.get('manifest_version') != 3:
    raise ValueError('仅支持 Manifest V3 的 Chromium 扩展')
if not isinstance(manifest.get('name'), str) or not manifest['name'] or not isinstance(manifest.get('version'), str):
    raise ValueError('扩展缺少名称或版本')
permissions = manifest.get('permissions', [])
hosts = manifest.get('host_permissions', [])
content_scripts = manifest.get('content_scripts', [])
if not isinstance(permissions, list) or not isinstance(hosts, list) or not isinstance(content_scripts, list):
    raise ValueError('扩展权限声明无效')
hosts = list(hosts)
# Content scripts can read matched pages without a separate host_permissions list.
for script in content_scripts:
    if not isinstance(script, dict):
        raise ValueError('扩展权限声明无效')
    matches = script.get('matches', [])
    if not isinstance(matches, list):
        raise ValueError('扩展权限声明无效')
    hosts.extend(matches)
if not all(isinstance(items, list) and len(items) <= 300 and all(isinstance(value, str) and len(value) <= 2048 for value in items) for items in [permissions, hosts]):
    raise ValueError('扩展权限声明无效')
print(json.dumps({'relative': str(manifest_path.parent.relative_to(destination)),
                  'name': manifest['name'][:200], 'version': manifest['version'][:100],
                  'description': str(manifest.get('description', ''))[:1000],
                  'key': str(manifest.get('key', ''))[:8192],
                  'permissions': list(dict.fromkeys(permissions)), 'hostPermissions': list(dict.fromkeys(hosts))}, ensure_ascii=False))
