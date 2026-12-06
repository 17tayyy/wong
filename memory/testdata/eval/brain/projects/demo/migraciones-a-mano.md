---
name: migraciones-a-mano
description: Las migraciones de la base de datos se lanzan a mano antes de cada release, nunca al arrancar
kind: decision
scope: project:demo
tags: [base-de-datos, release]
applies_to: [backend/migrations/**]
---

Alembic corre desde el portátil de quien despliega, con `alembic upgrade head`, antes de etiquetar la versión.
Si se lanza al arrancar, dos réplicas la corren a la vez.
