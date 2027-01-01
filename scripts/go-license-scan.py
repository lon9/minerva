#!/usr/bin/env python3
"""Classify the license of every Go module in the build closure (stdin: "<module> <dir>" lines).

go-licenses does not work with recent Go toolchains (stdlib packages have no module info), so
this inspects each module's LICENSE file text. Exits non-zero for copyleft or unrecognised
licenses; review those by hand and extend the checks below if a dependency is acceptable.
"""
import glob, os, re, sys

def classify(text):
    t = text[:6000].lower()
    if 'gnu affero' in t: return 'AGPL'
    if 'gnu lesser general public' in t: return 'LGPL'
    if 'gnu general public license' in t: return 'GPL'
    if 'server side public license' in t: return 'SSPL'
    if 'business source license' in t: return 'BUSL'
    if 'mozilla public license' in t: return 'MPL-2.0'
    if 'eclipse public license' in t: return 'EPL'
    if 'apache license' in t and 'version 2.0' in t: return 'Apache-2.0'
    if 'permission is hereby granted, free of charge' in t: return 'MIT'
    if 'redistribution and use in source and binary forms' in t: return 'BSD'
    if 'permission to use, copy, modify, and' in t and 'distribute' in t: return 'ISC'
    if 'unlicense' in t or 'public domain' in t: return 'Unlicense'
    return 'UNKNOWN'

OK = {'Apache-2.0', 'MIT', 'BSD', 'ISC', 'Unlicense'}
bad = []
for line in sys.stdin.read().splitlines():
    path, _, d = line.partition(' ')
    files = [f for f in sorted(glob.glob(d + '/*'))
             if re.match(r'(licen[sc]e|copying|unlicense)', os.path.basename(f), re.I) and os.path.isfile(f)]
    kind = classify(open(files[0], errors='ignore').read()) if files else 'NO-LICENSE-FILE'
    if kind not in OK:
        bad.append(f'{path}: {kind}')
if bad:
    print('Go modules with unreviewed licenses:\n  ' + '\n  '.join(bad), file=sys.stderr)
    sys.exit(1)
