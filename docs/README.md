# docs

| Read this | When |
|---|---|
| [COOKBOOK.md](COOKBOOK.md) | how to do a thing — pinning output, sessions, specs, measuring a run |
| [QRG.md](QRG.md) | every verb, flag, key and binding form, terse |
| [RECIPE_LANG.md](RECIPE_LANG.md) | the recipe format in full, with the reasoning |

And beside the code:

| | |
|---|---|
| [../README.md](../README.md) | install, configure a model, the first run |
| [../CONTEXT.md](../CONTEXT.md) | working *on* loom: layout, conventions, what was measured, the traps |
| [../CODEINDEX.md](../CODEINDEX.md) | what each Go file is for — `make find W="..."` searches it |
| [../context/runbooks/README.md](../context/runbooks/README.md) | how a runbook is shaped, and the base/supplemental split |
| [../kb/README.md](../kb/README.md) | the knowledge base, and what BM25 can and cannot do |
| [../templates/README.md](../templates/README.md) | what a new project starts as |
| [../workspace/README.md](../workspace/README.md) | where tools create things |

## The one rule

> **The model produces values. You decide what happens with them.**

The model never runs a tool, never picks a path, never takes a route you did not write. Most of
loom is there to keep that true, and where a rule looks arbitrary, that is usually why.
