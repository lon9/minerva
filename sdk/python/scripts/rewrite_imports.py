"""Moves the generated code under minerva_paas.gen (ADR-0192).

protoc derives Python imports from the proto package, so the generated modules import a top-level
`paas`, which the SDK does not install. Only import lines and the module name given to the protobuf
builder are rewritten: a blanket replace would corrupt serialized descriptors and RPC service names.

Usage: rewrite_imports.py dir <output dir>...   after protoc
       rewrite_imports.py plugin <protoc plugin>  as a protoc plugin wrapping that plugin
"""

import re
import subprocess
import sys
from pathlib import Path

_PREFIX = "minerva_paas.gen.paas."
_IMPORT = re.compile(r"^(\s*(?:from|import) )paas\.", re.MULTILINE)
_MODULE_NAME = re.compile(r"(BuildTopDescriptorsAndMessages\(DESCRIPTOR, ')paas\.")


def rewrite(source: str) -> str:
    return _MODULE_NAME.sub(rf"\g<1>{_PREFIX}", _IMPORT.sub(rf"\g<1>{_PREFIX}", source))


def _rewrite_dir(root: Path) -> None:
    for path in (*root.rglob("*.py"), *root.rglob("*.pyi")):
        path.write_text(rewrite(path.read_text(encoding="utf-8")), encoding="utf-8")


def _run_plugin(plugin: str) -> None:
    from google.protobuf.compiler import plugin_pb2

    result = subprocess.run([plugin], input=sys.stdin.buffer.read(), stdout=subprocess.PIPE, check=True)
    response = plugin_pb2.CodeGeneratorResponse.FromString(result.stdout)
    for file in response.file:
        file.content = rewrite(file.content)
    sys.stdout.buffer.write(response.SerializeToString())


if __name__ == "__main__":
    mode, *args = sys.argv[1:]
    if mode == "plugin":
        _run_plugin(args[0])
    elif mode == "dir":
        for arg in args:
            _rewrite_dir(Path(arg))
    else:
        raise SystemExit(f"unknown mode: {mode}")
