---
name: git-hooks-lentos
description: The pre-commit hooks take a minute on a cold cache
kind: pitfall
scope: project:demo
tags: [git, tooling]
---

The first commit after a fresh clone runs every linter from scratch. Run `pre-commit install --install-hooks` once.
