"""R3 historical checks (hist-d): guest ~/Downloads file-name policy (0.2.5 L8).

The audit found desktop-downloads.py accepting names such as U+202E, CON and
nul.txt that save-download.py refuses, and asked for one shared policy. Each
test asserts the fixed behaviour; a failure reproduces the finding. Scripts
under test are loaded by path, unchanged. Only fictitious names are used.
"""
import importlib.util
from pathlib import Path
import unittest

REPO = Path(__file__).resolve().parents[2]


def load(name, relative):
    spec = importlib.util.spec_from_file_location(name, REPO / relative)
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    return module


downloads = load('r3hd_desktop_downloads', 'internal/cage/desktop-downloads.py')
save_download = load('r3hd_save_download', 'internal/cage/save-download.py')
desktop_files = load('r3hd_desktop_files', 'internal/cage/desktop-files.py')

# The audit's examples first, then further spoofing and reserved forms.
SUSPICIOUS = [
    'report\u202efdp.exe',   # right-to-left override (audit)
    'CON',                   # Windows reserved device (audit)
    'nul.txt',               # reserved stem with extension (audit)
    'Com1.log',
    'lpt9',
    'aux.tar.gz',
    'prn ',
    'invoice.pdf.',
    'trailing ',
    '.',
    '..',
    '',
    'a/b.txt',
    'a\\b.txt',
    'c:evil.txt',
    'tab\there.txt',
    'line\nbreak.txt',
    'nel\x85.txt',            # C1 control
    'isolate\u2066x\u2069.txt',
    'mark\u200f.txt',
    'arabic\u061cmark.txt',
    'q?.txt',
    'star*.txt',
    'pipe|.txt',
    'quote".txt',
    'lt<.txt',
    'x' * 256,
    '\u6587' * 86,       # 258 UTF-8 bytes
    'lone\udc80.txt',       # lone surrogate (e.g. from a JSON escape)
]

ORDINARY = [
    'report.pdf',
    '会议纪要 2026-12.docx',
    'photo (1).png',
    '.hidden-notes.txt',
    'console.log',
    'nul-results.csv',
    'a' * 255,
]


def verdict(function, name):
    try:
        return bool(function(name))
    except Exception as error:  # noqa: BLE001 - a crash is not an acceptance
        return f'raised {type(error).__name__}'


class R3HistDL8DownloadNames(unittest.TestCase):
    def test_r3_hist_d_L8_suspicious_names_are_refused(self):
        accepted = []
        for name in SUSPICIOUS:
            result = verdict(downloads.valid_name, name)
            print('L8 desktop-downloads', ascii(name[:40]), result)
            if result is True:
                accepted.append(ascii(name))
        self.assertEqual(accepted, [], 'desktop-downloads.valid_name accepts suspicious names')

    def test_r3_hist_d_L8_ordinary_names_still_accepted(self):
        refused = [ascii(name[:40]) for name in ORDINARY if verdict(downloads.valid_name, name) is not True]
        self.assertEqual(refused, [], 'the stricter policy must not refuse ordinary names')

    def test_r3_hist_d_L8_one_policy_across_guest_scripts(self):
        disagreements = []
        for name in SUSPICIOUS + ORDINARY:
            ours = verdict(downloads.valid_name, name)
            others = {
                'save-download': verdict(save_download._is_valid_filename, name),
                'desktop-files': verdict(desktop_files._is_valid_filename, name),
            }
            for script, value in others.items():
                if (value is True) != (ours is True):
                    disagreements.append((ascii(name[:40]), 'desktop-downloads', ours, script, value))
        for row in disagreements:
            print('L8 disagreement', row)
        self.assertEqual(disagreements, [], 'guest file-name policies differ')


if __name__ == '__main__':
    unittest.main()
