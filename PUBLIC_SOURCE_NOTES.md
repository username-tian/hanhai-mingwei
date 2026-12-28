# Public source snapshot / 公开源码快照

Based on [RAGFlow (infiniflow/ragflow)](https://github.com/infiniflow/ragflow), released under the Apache License 2.0; see LICENSE and the original attribution and notices in README.md and source files. This repository contains the customized Hanhai Mingwei source snapshot.

This is a source-only export, not a database or production deployment migration. No actual credentials, private keys, user/project data, model weights, offline Docker image tar files or local caches are included. Public source has no original local Git history, preventing inadvertent disclosure of historical credentials. The original working repository remains unchanged.

- Go backend, Vite frontend, document service: see the original repository READMEs and build scripts.
- Copy docker/.env.example to docker/.env and set your own credentials and model endpoints. Config values beginning CHANGE_ME_ are placeholders; never reuse them in production.
- deployment/offline contains reusable templates only, not the prebuilt image archive; use your own image build/export and generate deployment secrets. Local user manuals and original test account records are not distributed.
- This snapshot is not a claim that every feature has passed end-to-end acceptance. The working project is still undergoing regression testing.
