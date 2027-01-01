"""Tests for license-notices.py. Run: python3 -I scripts/license_notices_test.py"""
import os
import subprocess
import sys
import tempfile
import unittest

SCRIPT = os.path.join(os.path.dirname(os.path.abspath(__file__)), 'license-notices.py')


class LicenseNoticesTest(unittest.TestCase):
    def setUp(self) -> None:
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.root = tmp.name
        self.write('go/LICENSE', 'go license text')
        self.write('own/LICENSE', 'own license text')

    def write(self, name: str, text: str) -> None:
        path = os.path.join(self.root, name)
        os.makedirs(os.path.dirname(path), exist_ok=True)
        with open(path, 'w', encoding='utf-8') as f:
            f.write(text)

    def run_script(self, lines: str) -> subprocess.CompletedProcess[str]:
        return subprocess.run(
            [sys.executable, '-I', SCRIPT, f'{self.root}/go', f'{self.root}/out.txt', 'cli', f'{self.root}/own/LICENSE'],
            input=lines, capture_output=True, text=True, check=False, timeout=30)

    def output(self) -> str:
        with open(f'{self.root}/out.txt', encoding='utf-8') as f:
            return f.read()

    def test_copies_module_and_package_notices_once(self) -> None:
        self.write('mod/LICENSE', 'module license text')
        self.write('mod/NOTICE', 'module notice text')
        self.write('mod/sub/LICENSE', 'nested license text')
        self.write('mod/sub/license.go', 'package sub')
        line = f'example.com/m\tv1.0.0\t{self.root}/mod\t{self.root}/mod/sub\n'

        result = self.run_script(line + line)

        self.assertEqual(result.returncode, 0, result.stderr)
        out = self.output()
        for text in ('own license text', 'go license text', 'module notice text', 'nested license text'):
            self.assertIn(text, out)
        self.assertEqual(out.count('module license text'), 1)
        self.assertNotIn('package sub', out)

    def test_fails_when_a_module_has_no_license_file(self) -> None:
        self.write('mod/main.go', 'package m')

        result = self.run_script(f'example.com/m\tv1.0.0\t{self.root}/mod\t{self.root}/mod\n')

        self.assertNotEqual(result.returncode, 0)
        self.assertIn('example.com/m', result.stderr)

    def test_accepts_an_empty_version_and_spaces_in_paths(self) -> None:
        self.write('my mod/LICENSE', 'module license text')

        result = self.run_script(f'example.com/m\t\t{self.root}/my mod\t{self.root}/my mod\n')

        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertIn('module license text', self.output())

    def test_fails_when_a_package_is_outside_its_module(self) -> None:
        self.write('mod/LICENSE', 'module license text')
        self.write('other/main.go', 'package other')

        result = self.run_script(f'example.com/m\tv1.0.0\t{self.root}/mod\t{self.root}/other\n')

        self.assertNotEqual(result.returncode, 0)
        self.assertIn('example.com/m', result.stderr)
        self.assertIn('outside', result.stderr)

    def test_fails_without_dependencies(self) -> None:
        self.assertNotEqual(self.run_script('').returncode, 0)


if __name__ == '__main__':
    unittest.main()
