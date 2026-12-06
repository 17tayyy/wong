---
name: ci-cache-de-pnpm
description: El CI pierde la caché de pnpm cuando cambia el lockfile y tarda el doble
kind: pitfall
scope: project:demo
tags: [ci, web]
sources:
  - file:demo/.github/workflows/web.yml
---

La clave de la caché es el hash de pnpm-lock.yaml. Un cambio en el lockfile la invalida entera.
