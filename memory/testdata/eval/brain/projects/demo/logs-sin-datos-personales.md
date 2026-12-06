---
name: logs-sin-datos-personales
description: Los logs no guardan emails ni teléfonos de los clientes
kind: pitfall
scope: project:demo
tags: [privacidad, logging]
---

El middleware de logging tapa los campos email y phone antes de escribir. Un log nuevo que imprima el pedido entero
se los salta: redact the order before you log it.
