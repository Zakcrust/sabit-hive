---
title: Production
section: Run it
order: 3
summary: Put a finished project on its own domain with a certificate, from the monitor. Set the Cloudflare token once, launch step by step, and scan what is already running.
---
## What it does

**More, Production** opens the launch view for the current project. When every backlog item of a project is done, the status panel also offers **Launch to production**. The view does four things:

1. **Cloudflare, once for the whole hive.** Paste an API token. The hive checks it with Cloudflare, lists the zones it can see and keeps the token in `~/.config/sabit-hive/cloudflare.env`, readable only by you. It is never shown again (only its last four characters), never written into a project, and never handed to agents. Make it in Cloudflare under My Profile, API Tokens, from the **Edit zone DNS** template, limited to your zone. Add Zone Settings Read to let the launch check the SSL mode.
2. **Domain.** Type the hostname. **Save and check DNS** writes it to the project's `.env.prod` and shows what Cloudflare would change: records to create, to change, or a CNAME that blocks the launch.
3. **Environment.** The variables of `.env.prod`, with their hints. Secrets such as `DATABASE_URL` are written to the file and never sent back: leave a secret field empty to keep what is stored. Ports are suggested from the ones nothing listens on and no project has reserved, and `CERTBOT_EMAIL` from another project's or the first notification address. `DATABASE_URL` is created for you by default: the hive makes `<database>_prod` and its own user in the shared Postgres, with a random password, as the apps already in production have. Untick the box to use a database you already have. Purging a project does not drop its `_prod` database.
4. **Launch.** Four steps, each runnable alone and again: **Release** (build, migrate, start under pm2), **DNS**, **nginx and certificate**, **Proxy and check**. **Run all steps** skips what the machine already shows as done. You type the domain once to allow a step to change the public site.

## The step that needs root

nginx and certbot need root. If the hive cannot `sudo` without a password, the step stops and shows the exact command to run in a terminal on the server. Run it, then press **Check again**: the state of every step is read from the machine, so the hive sees what you did. A passwordless sudo rule for the hive's user makes the hive run it itself.

## What is running

**What is running** is a scan of the machine, not a record the hive keeps. For the project it reads pm2 (the processes under the project folder, and their ports), which ports listen, the nginx sites that proxy to them or name the domain, the certificate nginx serves for each domain (issuer, expiry, whether it is valid for that name), the DNS records in Cloudflare and what a public resolver returns, and the health endpoints, locally and over HTTPS through nginx. The result is **Running**, **Partial** (with the missing pieces listed) or **Not running**.

It works on a project that was deployed by hand or by an older hive. **Scan every project** shows the same summary for all projects in one table. The API is `GET /api/projects/{p}/prod/scan` and `GET /api/prod/scan`.

## From a terminal

`make prod-launch ENV_FILE=.env.prod WITH_WEB=1` runs the same steps from the project folder. The hive runs the hive's own `scripts/prod-launch.sh` with `PROD_ROOT=<project>`, so a project does not need a copy of it. The script reads the token from the environment, from `.env.cloudflare` in the project if it has one, or from the hive's file.
