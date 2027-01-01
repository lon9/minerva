import sys
from pathlib import Path

# Generated code (`paas.*`) lives next to the hand-written package under src/.
sys.path.insert(0, str(Path(__file__).resolve().parent.parent / "src"))
