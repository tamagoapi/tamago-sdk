import sys

from tamagoapi import Tamago

tamago = Tamago("made-up-API-key", address=sys.argv[1])
loaded = set(sys.modules)
tamago.usage()
print([name for name in set(sys.modules) - loaded if not name.startswith("concurrent")])
