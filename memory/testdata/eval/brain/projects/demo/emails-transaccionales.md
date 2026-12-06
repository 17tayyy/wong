---
name: emails-transaccionales
description: Transactional emails go through the provider's API, with their templates kept in the repository
kind: reference
scope: project:demo
tags: [email]
sources:
  - file:demo/backend/mail/send.py
---

Templates live in backend/mail/templates. A retry sends the email again, so the send is keyed by the order.
