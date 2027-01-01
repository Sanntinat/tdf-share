# Deploying to AWS and Oracle Cloud

I keep the public demo of tdf-share on one of two hosts and move it between them without losing data: an Oracle Cloud Ampere A1 VM that costs nothing, and an AWS Graviton instance that I turn on only while someone is looking at it. Both run the same images and the same compose files from [self-hosting.md](self-hosting.md). Only one is live at a time, chosen by where the domain points.

```
                    DuckDNS name
                         │  points at one of them
          ┌──────────────┴──────────────┐
   AWS t4g.small (arm64)         OCI A1.Flex (arm64)
   Elastic IP                    reserved public IP
   Caddy + the compose stack     Caddy + the compose stack
          └──────────────┬──────────────┘
                 S3 bucket (AWS)
        nightly and switch backups, age-encrypted
```

None of this is needed to self-host tdf-share. It is one way to do it, and the scripts underneath (`deploy/scripts/`) work on any server with Docker.

## What you need

- A [DuckDNS](https://www.duckdns.org) subdomain and its token. Any DNS provider works if you replace `dns-update.sh`.
- An AWS account, an Oracle Cloud account, or both. Terraform 1.9 or later.
- An SSH key pair for GitHub Actions (`ssh-keygen -t ed25519 -f deploy-key -N ''`), plus your own public key.
- An [age](https://github.com/FiloSottile/age) key pair for backups (`age-keygen -o backup.key`). The private key never goes to GitHub or to either cloud: keep it in a password manager.

## 1. Create the hosts

```bash
cd deploy/terraform/aws
cp terraform.tfvars.example terraform.tfvars   # keys, budget email
terraform init && terraform apply
```

This creates a VPC with one public subnet, a `t4g.small` (2 GB, one of the types the AWS Free plan allows) with an encrypted 30 GB disk and IMDSv2, an Elastic IP, a private versioned S3 bucket for backups (30 day expiry), an IAM role that GitHub Actions on `main` can assume to read and write that bucket and to start and stop that one instance, and a monthly budget that emails at 80% and when the forecast passes the limit. If the account already has the GitHub OIDC provider, set `create_github_oidc_provider = false`.

```bash
cd deploy/terraform/oci
cp terraform.tfvars.example terraform.tfvars   # tenancy, home region, keys
terraform init && terraform apply
```

This creates a VCN, an Ampere A1 instance with 2 OCPU and 12 GB (half of the Always Free allowance) on Ubuntu 24.04, a reserved public IP, and a budget that emails at the first cent spent. Credentials come from `~/.oci/config` (`oci setup config`). A1 capacity runs out in some regions; if the launch fails with "Out of host capacity", retry later or change `availability_domain_index`.

Both hosts boot with the same [cloud-init](../deploy/host/cloud-init.yaml): Docker and Compose, a `deploy` user that only accepts keys, unattended security updates, fail2ban, and a 2 GB swap file. On Oracle's Ubuntu image it also opens 80 and 443 in iptables, which blocks everything but SSH by default.

State stays local (`terraform.tfstate`, ignored by git). Back it up, or move it to a remote backend if more than one person applies.

## 2. Configure the repository

Collect the host keys once both hosts are up, so the workflows never trust a host blindly:

```bash
ssh-keyscan -t ed25519 <aws-ip> <oci-ip> > known_hosts
```

In **Settings → Environments**, create `production` and add:

| Kind | Name | Value |
| --- | --- | --- |
| secret | `PROD_ENV` | the whole `.env`, from `deploy/scripts/new-env.sh your-name.duckdns.org` |
| secret | `DEPLOY_SSH_KEY` | the private half of `deploy-key` |
| secret | `SSH_KNOWN_HOSTS` | the `known_hosts` file above |
| secret | `DUCKDNS_TOKEN` | from duckdns.org |
| variable | `DOMAIN` | `your-name.duckdns.org` |
| variable | `AWS_HOST`, `OCI_HOST` | the `public_ip` outputs |
| variable | `AWS_ROLE_ARN`, `BACKUP_BUCKET`, `AWS_INSTANCE_ID` | the AWS outputs |
| variable | `BACKUP_AGE_RECIPIENT` | the `age1...` public key |
| variable | `DEPLOY_ENABLED` | `true`, once everything above is set |

Restricting the environment to the `main` branch keeps pull requests away from the secrets.

## 3. First deploy

Point the name at the host you want live, then run **Deploy** by hand:

```bash
DUCKDNS_TOKEN=... deploy/scripts/dns-update.sh your-name.duckdns.org <oci-ip>
```

From then on, every push to `main` publishes the images and deploys them to the live host. Running **Deploy** with the other host as the target stages it (files, `.env`, images) without starting anything, so a later switch only has to move data.

## Turning the AWS host on and off

Run **Demo power** with `start` before a demo and `stop` after it. Start boots the instance, waits for SSH and runs **Deploy** against it, so it always comes back with the current `main`. Stop takes a backup to S3 (when backups are set up) and shuts the instance down. The disk and the Elastic IP stay, so the site returns with its data at the same address. `status` only reports the state.

The same workflow stops the host every night at 04:00 Buenos Aires time, in case it was left running. While the host is off, **Deploy** and **Backup** notice that it does not answer and skip it instead of failing.

## Moving between hosts

Run **Switch host** and pick the host that should go live. It:

1. Stages the target.
2. Stops Caddy on the source, so nothing is written during the move, and takes a backup.
3. Encrypts the backup with age and uploads it to S3.
4. Restores it on the target and checks every service from inside the host.
5. Points the DuckDNS name at the target and waits until HTTPS answers there. Caddy gets the certificate on the first request.
6. Stops the source. Its volumes stay, as a fallback.

If any step fails before the last one, the workflow points DNS back at the source and starts Caddy there again. The site is down for a few minutes during a switch, mostly while DNS changes and the target gets its certificate.

## Backups

**Backup** runs every night against the live host and uploads an age-encrypted archive to S3. To restore one by hand:

```bash
aws s3 cp s3://<bucket>/backups/<name>.tar.age .
age -d -i backup.key <name>.tar.age | ssh deploy@<host> 'cd /opt/tdf-share && FORCE=1 deploy/scripts/restore.sh'
```

The host needs the same `.env` the backup was taken with (the `PROD_ENV` secret), since the Keycloak client secrets live in both.

## Costs

The Oracle host fits in Always Free. On AWS, a `t4g.small` costs about 0.017 USD an hour while it runs, about 12 USD for a whole month. Stopped, only the disk (about 2.40 USD a month) and the Elastic IP (about 3.60 USD a month) are left, so switching it on just for demos keeps it to a few dollars. On an account with the AWS Free plan all of this comes out of the sign-up credits.

The whole stack idles at about 800 MB of memory, most of it Keycloak, whose heap is capped at 512 MB in `compose.prod.yml`. The 2 GB swap file from cloud-init covers the peaks. The budgets on both accounts email before a surprise. The S3 bucket holds a few megabytes.
