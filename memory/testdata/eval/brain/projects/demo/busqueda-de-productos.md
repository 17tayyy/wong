---
name: busqueda-de-productos
description: La búsqueda de productos usa el índice de texto de Postgres, no un servicio aparte
kind: decision
scope: project:demo
tags: [catalogo]
applies_to: [backend/search/**]
---

Con veinte mil productos el índice GIN responde en milisegundos. Un servicio aparte no compensa todavía.
