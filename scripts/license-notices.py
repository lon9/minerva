#!/usr/bin/env python3
"""Write the third-party license notices that ship next to a released binary.

stdin: "<module>\t<version>\t<module dir>\t<package dir>" lines (tab separated; the version may be
empty) for every dependency package linked into the binary, over all release targets
(scripts/build-cli.sh).
argv: <Go root> <output file> <name of the binary> <license file of the binary>...

For each module it copies the LICENSE, NOTICE, COPYING and PATENTS files found between each
linked package and the module root, so code under its own license inside a module is included.
Exits non-zero if a module has no license file or a package is outside its module directory.
"""
import os
import re
import sys

NOTICE_FILE = re.compile(r'(licen[sc]e|copying|unlicense|notice|patents)', re.I)
SOURCE_SUFFIXES = ('.go', '.s', '.c', '.h')


def notice_files(directory: str) -> list[str]:
    return [
        os.path.join(directory, name)
        for name in sorted(os.listdir(directory))
        if NOTICE_FILE.match(name)
        and not name.endswith(SOURCE_SUFFIXES)
        and os.path.isfile(os.path.join(directory, name))
    ]


def read(path: str) -> str:
    with open(path, encoding='utf-8', errors='replace') as f:
        return f.read().rstrip() + '\n'


def section(title: str, body: str) -> str:
    return f'\n{"=" * 80}\n{title}\n{"=" * 80}\n\n{body}'


def main(go_root: str, output: str, binary: str, own_licenses: list[str]) -> None:
    modules = {}
    for line in sys.stdin.read().splitlines():
        path, version, module_dir, package_dir = line.split('\t')
        files = modules.setdefault((path, version, module_dir), set())
        current = package_dir
        while True:
            files.update(notice_files(current))
            if os.path.samefile(current, module_dir):
                break
            parent = os.path.dirname(current)
            if parent == current:
                sys.exit(f'license-notices: {package_dir} is outside the module directory of {path}')
            current = parent

    if not modules:
        sys.exit('license-notices: no dependencies on stdin')
    missing = [path for (path, _, _), files in modules.items() if not files]
    if missing:
        sys.exit('license-notices: no license file in ' + ', '.join(sorted(missing)))

    parts = [f'{binary}: license and third-party notices\n']
    for path in own_licenses:
        parts.append(section(f'{binary} ({path})', read(path)))
    parts.append(section('Go standard library and runtime', read(os.path.join(go_root, 'LICENSE'))))
    for (path, version, module_dir), files in sorted(modules.items()):
        for file in sorted(files):
            relative = os.path.relpath(file, module_dir)
            parts.append(section(f'{path} {version}: {relative}', read(file)))

    with open(output, 'w', encoding='utf-8') as f:
        f.write(''.join(parts))


if __name__ == '__main__':
    if len(sys.argv) < 5:
        sys.exit(__doc__)
    main(sys.argv[1], sys.argv[2], sys.argv[3], sys.argv[4:])
