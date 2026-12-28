---
sidebar_position: 7
title: "Fault Drills and Rollback"
sidebar_label: "Fault Drills and Rollback"
slug: /fault_drill_and_rollback
---

# Fault Drills and Rollback

:::danger Not yet rehearsed
The drills below were written from the configuration and the code, and none of them has been run on a deployment. "What you must see" states the behaviour the system is required to have. Treat the first run of each drill as a test of this page as well, and correct the page wherever it is wrong.
:::

Run every drill on a host that is not serving users, with a copy of the data. For each drill, write down what you did, how long it took, what you saw, and anything unexpected.

## Before any drill

1. Take a full backup ([Backup and Restore](./backup_and_restore_v1.md), steps 1–2) and keep `docker/.env` and the configuration template next to it.
2. Note the release in use:

   ```bash
   docker compose -p docker -f docker/docker-compose.yml images
   ```

3. Have the images of that release on the host (`docker image ls`), so that a rollback does not depend on a registry. This matters most on an offline host.

The commands below use the default project name `docker`. Add `-p <name>` when the deployment uses another one.

## Drill 1: Restore on another host

**Do:** steps 3–4 of Backup and Restore on a second host.

**What you must see:**
- Sign-in works.
- Datasets and files are listed.
- A document parsed before the backup is retrieved from.
- An agent or app answers.
- The audit log in the admin console shows the events from before the backup.

If something is missing, compare it with the volumes the restore loop reported: it prints one line for every volume of the deployment.

## Drill 2: Model endpoint unreachable

**Do:** in the model settings, change the address of a provider instance to one that does not answer, then ask a question.

**What you must see:**
- The answer fails with an error that names the model.
- Retrieval testing, file preview, and the audit log keep working.
- Verification of the model in model settings fails and gives the reason.

**Do:** restore the address. The next answer must succeed without any other change.

## Drill 3: Object storage stopped

**Do:**

```bash
docker compose -p docker -f docker/docker-compose.yml stop minio
```

**What you must see:**
- Uploading a document fails with an error, not with a document that never parses.
- Preview and download fail with an error, not with an empty file.

**Do:** start MinIO again (`start minio`). Preview and download must work without restarting 瀚海明微.

## Drill 4: Metadata database stopped

**Do:**

```bash
docker compose -p docker -f docker/docker-compose.yml stop mysql
```

**What you must see:**
- Sign-in and every list fail with an error.
- The server log shows the connection failure.

**Do:** start MySQL again (`start mysql`). The next request must succeed without restarting 瀚海明微.

## Drill 5: Audit store stopped

Applies when ClickHouse is enabled, which is where the audit events are kept.

**Do:**

```bash
docker compose -p docker -f docker/docker-compose.yml stop clickhouse
```

**What you must see:**
- Business functions keep working.
- Sign in and out a few times while it is stopped, then start ClickHouse again (`start clickhouse`).
- In the admin console, the audit log's chain status reports the chain whole, and the sequence numbers of the sign-in events have no gap.

A broken chain that is reported here is a real finding: events were lost. Record the sequence number it reports.

## Rollback to the previous release

Use it when a new release fails its checks after an upgrade.

1. Stop:

   ```bash
   docker compose -p docker -f docker/docker-compose.yml down
   ```

2. Restore the volumes from the backup taken before the upgrade (Backup and Restore, step 3). Do not start the previous release on the newer release's metadata database: a migration is not reversed by starting older code.
3. Put back the previous release's `docker/.env`, configuration template, and Compose files, and start it:

   ```bash
   docker compose -p docker -f docker/docker-compose.yml up -d
   ```

4. Run the checks of Drill 1.

Data written after the upgrade is not in that backup. Export what must be kept before rolling back.
