---
name: db-pool-agotado
description: Con más de veinte workers el pool de conexiones de la db se agota
kind: pitfall
scope: project:demo
tags: [db, rendimiento]
---

Cada worker abre cinco conexiones y Postgres admite cien. Too many connections means the pool is exhausted.
