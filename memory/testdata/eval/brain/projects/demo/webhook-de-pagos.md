---
name: webhook-de-pagos
description: El webhook de pagos responde 401 cuando rota el secreto de firma
kind: pitfall
scope: project:demo
tags: [pagos]
keys: [stripe, payment webhook, signature, unauthorized]
---

El secreto vive en dos sitios: el panel del proveedor y la variable del servidor. Hay que cambiar los dos a la vez.
