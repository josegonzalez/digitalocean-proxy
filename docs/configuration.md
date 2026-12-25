# Configuration

digitalocean-proxy reads one YAML config. The config lists the keys agents use, and for each key the DigitalOcean resources that key may create and how many.

Every example on this page is a complete config. Each one needs two environment variables set before it loads: `DIGITALOCEAN_PROXY_KEY_AGENT_1` and `DO_TOKEN_AGENT_1`.

## Where the config comes from

digitalocean-proxy reads its config from a file, or from an environment variable when you can't put a file on the host.

The environment variable exists because some platforms only let you set environment variables. A Dokku app deployed with docket is one: docket does not upload files.

Read the config from a file:

```shell
digitalocean-proxy server --config /etc/digitalocean-proxy.yml
```

Read the config from an environment variable:

```shell
export DIGITALOCEAN_PROXY_CONFIG="$(cat digitalocean-proxy.yml)"
digitalocean-proxy server
```

- `--config` defaults to `digitalocean-proxy.yml` in the working directory.
- When `DIGITALOCEAN_PROXY_CONFIG` is set and not empty, its value is the YAML config and no file is read.
- Setting `DIGITALOCEAN_PROXY_CONFIG` and passing `--config` at the same time is a startup error, so there is never a question of which one won.
- digitalocean-proxy listens on the port in `PORT`, 5000 by default.

## Top-level fields

The top level holds the list of keys and three optional settings that apply to every key.

You only need the optional settings for tests, for budgets, or when DigitalOcean is slow to report changes.

```yaml
upstream: https://api.digitalocean.com
volume_price_per_gb_usd: 0.10
pending_timeout: 1h
keys:
  - name: agent-1
    key_env: DIGITALOCEAN_PROXY_KEY_AGENT_1
    token_env: DO_TOKEN_AGENT_1
    firewalls: {max: 2}
```

| Field | Required | Default | Description |
| --- | --- | --- | --- |
| `keys` | yes | | The keys agents use. See [Keys](#keys). |
| `upstream` | no | `https://api.digitalocean.com` | Where allowed requests are forwarded. Change it to point at a fake API in tests. |
| `volume_price_per_gb_usd` | no | `0.10` | The monthly price of 1 GB of volume storage. Only budgets use it. Must be greater than 0. |
| `pending_timeout` | no | `1h` | How long a change is remembered when DigitalOcean never reports it. See [Pending changes](#pending-changes). Must be a positive duration. |

## Keys

A key is what an agent sends as its DigitalOcean API token. Each key has its own policy and its own real DigitalOcean token, which the agent never sees.

Secrets are not written in the config. Each key names the environment variables that hold them, so the config file can be shared and reviewed without leaking a token.

Each key needs its own DigitalOcean team. digitalocean-proxy keeps no database: it counts what a key has by asking DigitalOcean what exists in the team. Anything else in the team counts against the key's limits.

```yaml
keys:
  - name: agent-1
    key_env: DIGITALOCEAN_PROXY_KEY_AGENT_1
    token_env: DO_TOKEN_AGENT_1
    audit: false
    budget_monthly_usd: 40
    firewalls: {max: 2}
```

| Field | Required | Description |
| --- | --- | --- |
| `name` | yes | The name used in logs. Must be unique. |
| `key_env` | yes | The environment variable holding the value the agent sends as its token. |
| `token_env` | yes | The environment variable holding the real DigitalOcean token for this key's team. |
| `audit` | no | When `true`, requests outside the policy are logged and forwarded. See [Audit mode](#audit-mode). Default `false`. |
| `budget_monthly_usd` | no | A cap on the estimated monthly run rate. See [Budget](#budget). Must be greater than 0. |

Startup fails when:

- an environment variable named by a key is missing or empty
- two keys share a name, a key value or a real token. Two keys on one token would share a team, and each would count the other's resources.

## Deny by default

A key can only touch the resource types its policy has a section for. A resource section that is absent is fully blocked, reads included.

Without this rule, every resource type digitalocean-proxy does not know about would be a way around the limits. An agent with a key limited to two Droplets could still create an App Platform app.

This config allows firewalls and nothing else:

```yaml
keys:
  - name: agent-1
    key_env: DIGITALOCEAN_PROXY_KEY_AGENT_1
    token_env: DO_TOKEN_AGENT_1
    firewalls: {max: 2}
```

- Account, size, region, image and action reads are always allowed, because the Terraform provider needs them for every resource.
- `max: 0` on a section allows reads and deletes but no creates. Negative numbers are a startup error.
- A missing required field, an empty list, an empty map or an unknown field is a startup error. Startup lists every problem it finds, and [validate](#validating-a-config) finds them without starting the server.
- Entries under `droplets.sizes`, `volumes.classes`, `databases.sizes` and `kubernetes.node_sizes` need a `max` of at least 1. An entry without its own `regions`, `images` or `engines` uses the section's list. When neither sets one, it is a startup error.
- See [What is blocked](#what-is-blocked) for the routes that are blocked even inside an allowed section.

## Droplets

The `droplets` section limits how many Droplets of each size a key can have, and which regions and images each size can use.

Limits are per size because sizes differ so much in price. One overall count would let an agent spend its whole allowance on the largest size. A size that is not listed is not allowed at all.

```yaml
keys:
  - name: agent-1
    key_env: DIGITALOCEAN_PROXY_KEY_AGENT_1
    token_env: DO_TOKEN_AGENT_1
    droplets:
      max: 3
      regions: [nyc3]
      images: [ubuntu-24-04-x64]
      backups: false
      sizes:
        s-1vcpu-1gb: {max: 2}
        s-1vcpu-2gb: {max: 1, regions: [nyc3, sfo3], images: [ubuntu-24-04-x64]}
```

| Field | Required | Description |
| --- | --- | --- |
| `sizes` | yes | The allowed sizes. Each entry needs `max`, the number of Droplets of that size that can exist. |
| `sizes.<size>.regions` | no | The regions this size can be created in. Defaults to the section's `regions`. |
| `sizes.<size>.images` | no | The images this size can be created from or rebuilt to. Defaults to the section's `images`. |
| `regions` | no | The default region list for sizes that don't set their own. |
| `images` | no | The default image list for sizes that don't set their own. |
| `max` | no | A cap on all Droplets, including existing ones whose size is not listed. |
| `backups` | no | When `true`, allows `backups`, `backup_policy` and the backup actions, for all sizes. Default `false`, because backups add cost. |

- Droplets count whatever their power state. A powered-off Droplet is still billed.
- A resize must target a listed size, and the Droplet's region must be in that size's `regions`.
- A rebuild's image must be in the `images` of the Droplet's current size.
- Image lists are checked on create and rebuild only. A resize does not check the Droplet's image, because DigitalOcean can move an image name to a new image, leaving an existing Droplet with no image name.
- An image given as a number, such as a snapshot ID, is compared as text. It is rejected unless that number is in the list.
- A resize holds a slot in both sizes for a while. See [Pending changes](#pending-changes).
- Allowed actions: `power_on`, `power_off`, `shutdown`, `reboot`, `power_cycle`, `rename`, `enable_ipv6`, `enable_private_networking`, `disable_backups`, `resize`, `rebuild`, and `snapshot` when the key has a `snapshots` section. Every other action is refused.

## Volumes

The `volumes` section limits volumes by size class and by region.

A plain count is not enough for volumes, because a volume can be any size. Size classes give you the same per-size counts Droplets have, and a region total caps the GB an agent can hold in one region.

```yaml
keys:
  - name: agent-1
    key_env: DIGITALOCEAN_PROXY_KEY_AGENT_1
    token_env: DO_TOKEN_AGENT_1
    volumes:
      max: 3
      regions: [nyc3]
      classes:
        - {max_size_gb: 50, max: 2}
        - {max_size_gb: 100, max: 1, regions: [nyc3]}
      region_limits:
        nyc3: {max_total_gb: 150}
```

| Field | Required | Description |
| --- | --- | --- |
| `classes` | yes | The size classes. Each needs `max_size_gb` and `max`, the number of volumes that can exist in that class. No two classes can share a `max_size_gb`. |
| `classes[].regions` | no | The regions this class can be created in. Defaults to the section's `regions`. |
| `regions` | no | The default region list for classes that don't set their own. |
| `max` | no | A cap on all volumes. |
| `region_limits.<region>.max_total_gb` | no | A cap on the total size of volumes in that region. |

- A volume counts in the class with the smallest `max_size_gb` that is at least its size. In the example, a 30 GB volume is in the 50 class and an 80 GB volume is in the 100 class.
- A small volume does not spill into a larger class. With two 10 GB volumes, the 50 class is full and a third 10 GB volume is rejected, although the 100 class is empty.
- A volume larger than every class can't be created. An existing one counts toward `max` and the region total only.
- Volumes can't be created from a snapshot.
- Allowed actions: `attach`, `detach` and `resize`.

## Firewalls, VPCs, domains and reserved IPs

These four sections limit networking resources by count, with region or name allowlists where DigitalOcean has them.

Firewalls are limited by count only, because a firewall has no region in DigitalOcean.

```yaml
keys:
  - name: agent-1
    key_env: DIGITALOCEAN_PROXY_KEY_AGENT_1
    token_env: DO_TOKEN_AGENT_1
    firewalls: {max: 2}
    vpcs: {max: 2, regions: [nyc3]}
    domains: {max: 1, names: [agents.example.com]}
    reserved_ips: {max: 1, regions: [nyc3]}
```

| Field | Required | Description |
| --- | --- | --- |
| `firewalls.max` | yes | The number of firewalls that can exist. |
| `vpcs.max` | yes | The number of VPCs that can exist. This includes the default VPC DigitalOcean creates in each region, so leave room for it. |
| `vpcs.regions` | yes | The regions VPCs can be created in. |
| `domains.max` | one of the two | The number of domains that can exist. |
| `domains.names` | one of the two | The domains the key may create and use. When set, every request that names a domain, records included, must name a listed one. |
| `reserved_ips.max` | yes | The number of reserved IPs that can exist. |
| `reserved_ips.regions` | yes | The regions reserved IPs can be created in. |

- `reserved_ips` also covers the old name for the same resource, floating IPs.
- A reserved IP is created by region and then assigned. Creating one directly on a Droplet is rejected.

## SSH keys and tags

The `ssh_keys` and `tags` sections have no counts. They set whether the key can read these resources or also change them.

Read access to SSH keys is usually enough: an agent needs to name an existing key when it creates a Droplet, and does not need to add keys to the team.

```yaml
keys:
  - name: agent-1
    key_env: DIGITALOCEAN_PROXY_KEY_AGENT_1
    token_env: DO_TOKEN_AGENT_1
    ssh_keys: {access: read}
    tags: {access: write}
```

- `access: read` allows reads.
- `access: write` also allows create, update and delete.
- Tags named inside another resource's body, such as a Droplet's `tags`, are passed through whatever the `tags` section says. The Terraform provider needs `tags` write access to change the tags of an existing resource.

## Load balancers

The `load_balancers` section limits load balancers by count, size, region and type.

Size matters because a load balancer is billed per size unit.

```yaml
keys:
  - name: agent-1
    key_env: DIGITALOCEAN_PROXY_KEY_AGENT_1
    token_env: DO_TOKEN_AGENT_1
    load_balancers: {max: 1, max_size_unit: 2, regions: [nyc3], types: [REGIONAL]}
```

| Field | Required | Description |
| --- | --- | --- |
| `max` | yes | The number of load balancers that can exist. |
| `max_size_unit` | yes | The largest size allowed, in size units. |
| `regions` | yes | The regions load balancers can be created in. |
| `types` | yes | The allowed types: `REGIONAL`, `REGIONAL_NETWORK` or `GLOBAL`. |

- The old size names count as `lb-small` 1, `lb-medium` 3 and `lb-large` 6. A request with no size counts as 1.
- A request with no `type` is `REGIONAL`. Only a `GLOBAL` load balancer can leave out the region.
- The section also allows reading certificates, because the Terraform provider looks them up while building a load balancer.

## Projects

The `projects` section limits how many projects a key can have.

```yaml
keys:
  - name: agent-1
    key_env: DIGITALOCEAN_PROXY_KEY_AGENT_1
    token_env: DO_TOKEN_AGENT_1
    projects: {max: 2}
```

- `max` includes the team's default project, so `max: 2` allows one project of the agent's own.

## Snapshots

The `snapshots` section limits Droplet snapshots and volume snapshots separately.

Snapshots are billed for as long as they exist, and nothing else in the policy counts them.

```yaml
keys:
  - name: agent-1
    key_env: DIGITALOCEAN_PROXY_KEY_AGENT_1
    token_env: DO_TOKEN_AGENT_1
    snapshots: {max_droplet: 2, max_volume: 2}
```

| Field | Required | Description |
| --- | --- | --- |
| `max_droplet` | yes | The number of Droplet snapshots that can exist. |
| `max_volume` | yes | The number of volume snapshots that can exist. |

- Taking a Droplet snapshot is a Droplet action, so the key also needs a `droplets` section.
- A snapshot can't be used as a Droplet image unless its ID is in a size's `images`, and can't be used to create a volume.
- A new Droplet snapshot takes a while to appear in DigitalOcean's listing. See [Pending changes](#pending-changes) for how it is counted in the meantime.

## Databases

The `databases` section limits managed database clusters by node size, engine, region and storage.

The limit is on nodes, not clusters, because a cluster is billed per node. A three-node cluster costs three times a one-node cluster of the same size.

```yaml
keys:
  - name: agent-1
    key_env: DIGITALOCEAN_PROXY_KEY_AGENT_1
    token_env: DO_TOKEN_AGENT_1
    databases:
      max: 1
      engines: [pg]
      regions: [nyc3]
      max_storage_mib: 61440
      sizes:
        db-s-1vcpu-1gb: {max: 2}
```

| Field | Required | Description |
| --- | --- | --- |
| `sizes` | yes | The allowed node sizes. Each entry needs `max`, the number of nodes of that size that can exist across all clusters. |
| `sizes.<size>.engines` | no | The engines this size can run. Defaults to the section's `engines`. |
| `sizes.<size>.regions` | no | The regions this size can run in. Defaults to the section's `regions`. |
| `engines` | no | The default engine list for sizes that don't set their own. |
| `regions` | no | The default region list for sizes that don't set their own. |
| `max` | no | A cap on the number of clusters. |
| `max_storage_mib` | no | The largest `storage_size_mib` a request can ask for. When it is not set, a request that names `storage_size_mib` is rejected. |

- A resize must name both `size` and `num_nodes`.
- A migrate must target a region in the lists of the cluster's size.
- Storage autoscaling must be off, because it grows storage without a request digitalocean-proxy could check.
- Databases can't be created from a backup.
- Database, user, pool and topic names must match `[A-Za-z0-9._-]+`.

## Kubernetes

The `kubernetes` section limits clusters by count and region, and worker nodes by size.

Worker nodes are Droplets, and they are what a cluster is billed for. An autoscaling pool is counted at its largest possible size, because the cluster can grow to that size without sending a request.

```yaml
keys:
  - name: agent-1
    key_env: DIGITALOCEAN_PROXY_KEY_AGENT_1
    token_env: DO_TOKEN_AGENT_1
    kubernetes:
      max: 1
      regions: [nyc3]
      ha: false
      node_sizes:
        s-2vcpu-4gb: {max: 3}
```

| Field | Required | Description |
| --- | --- | --- |
| `max` | yes | The number of clusters that can exist. |
| `regions` | yes | The regions clusters can be created in. |
| `node_sizes` | yes | The allowed node sizes. Each entry needs `max`, the number of nodes of that size that can exist across all pools and clusters. |
| `ha` | no | When `true`, allows a high-availability control plane. Default `false`. |

- An autoscaling pool counts as the largest of its `max_nodes`, `min_nodes` and `count`.
- Unless `ha: true`, a cluster create must say `ha: false`. Leaving it out is rejected, because DigitalOcean turns it on by default for newer versions.
- With a `kubernetes` section, worker Droplets are left out of the Droplet counts and budget, and Droplet actions and deletes on them are refused. Without one, they count as ordinary Droplets.

> A running cluster creates load balancers and volumes on its own, for Services and persistent volumes. Those requests do not go through digitalocean-proxy, so they show up in its counts but can't be refused. Surge upgrades add temporary nodes the same way. Use DigitalOcean's team resource limits as the cap for these.

## Pending changes

digitalocean-proxy remembers the resizes it forwarded until DigitalOcean reports them.

A resize is asynchronous: DigitalOcean accepts it, then keeps listing the old value for a while. Counting from the listing alone would let two resizes into the last free slot both pass, and would free the old slot before a resize that later fails.

With this config, resizing the one `s-1vcpu-1gb` Droplet to `s-1vcpu-2gb` uses a slot in both sizes until DigitalOcean lists the new size. Until then, a create of either size is rejected:

```yaml
pending_timeout: 1h
keys:
  - name: agent-1
    key_env: DIGITALOCEAN_PROXY_KEY_AGENT_1
    token_env: DO_TOKEN_AGENT_1
    droplets:
      regions: [nyc3]
      images: [ubuntu-24-04-x64]
      sizes:
        s-1vcpu-1gb: {max: 1}
        s-1vcpu-2gb: {max: 1}
```

The changes that are remembered: Droplet resizes, volume resizes, database resizes and migrations, and Kubernetes node pool updates.

- Until DigitalOcean lists the new value, the resource counts at both its listed and its requested value. A volume being resized holds a slot in both classes and counts at the larger size. A database being migrated is treated as being in both regions.
- A change is remembered unless DigitalOcean answers it with a 4xx status. A server error, a timeout or a dropped connection counts as "may have happened".
- A requested value is forgotten when the listing reports it, when the resource is no longer listed, or `pending_timeout` after it was recorded.

The timeout has consequences:

- A change DigitalOcean accepts and then fails keeps holding its extra slot until the timeout.
- So does a requested value that a later change replaced before DigitalOcean listed it. A Droplet resized from one size to another and straight back holds a slot in the second size. A node pool scaled from 2 to 5 to 1 counts as 5.
- A change still running after the timeout is no longer counted twice.

Give per-size limits headroom for resizes.

Droplet snapshots are also asynchronous, and are counted with a floor. Each forwarded snapshot action raises the floor, an accepted delete of a Droplet snapshot lowers it, and it expires after `pending_timeout`. The count used for `max_droplet` is the larger of the listed count and the floor.

Pending changes and the snapshot floor are kept in memory and are lost on restart.

## Budget

`budget_monthly_usd` caps an estimate of what the key's team costs per month.

Counts cap how many resources exist. A budget caps the mix: with a budget, an agent can have several small Droplets or one large one, without you writing a limit for every combination.

```yaml
volume_price_per_gb_usd: 0.10
keys:
  - name: agent-1
    key_env: DIGITALOCEAN_PROXY_KEY_AGENT_1
    token_env: DO_TOKEN_AGENT_1
    budget_monthly_usd: 40
    droplets:
      regions: [nyc3]
      images: [ubuntu-24-04-x64]
      sizes:
        s-1vcpu-1gb: {max: 10}
        s-1vcpu-2gb: {max: 10}
    volumes:
      regions: [nyc3]
      classes:
        - {max_size_gb: 200, max: 10}
```

The run rate is the sum of:

- each Droplet at its size's monthly price
- each Kubernetes node at its size's monthly price
- total volume GB times `volume_price_per_gb_usd`

Rules:

- A change is rejected only when it adds cost and the result would be over the budget. A downsize is never rejected by the budget, so a team that is already over can still shrink.
- Prices come from DigitalOcean's size list and are cached for an hour. A size that is not in that list is rejected.

> This is an estimate of run rate, not the bill. It does not cover load balancers, databases, snapshots, backups, reserved IPs, the Kubernetes control plane or bandwidth.

## Audit mode

A key with `audit: true` logs what it would have rejected and forwards the request anyway.

Use it to try a policy against a real Terraform run before enforcing it. A policy that is too tight otherwise fails the run partway through, and you find the problems one at a time.

```yaml
keys:
  - name: agent-1
    key_env: DIGITALOCEAN_PROXY_KEY_AGENT_1
    token_env: DO_TOKEN_AGENT_1
    audit: true
    droplets:
      regions: [nyc3]
      images: [ubuntu-24-04-x64]
      sizes:
        s-1vcpu-1gb: {max: 2}
```

- Would-be rejections are logged with the decision `would_reject`. See [Requests and responses](#requests-and-responses) for the log line.
- An unknown key, a malformed path and an oversized body are still refused.
- Pending changes and the snapshot floor are tracked as in normal mode.
- digitalocean-proxy logs a warning at startup for each key in audit mode, because such a key has no limits.

## Generating a config

`digitalocean-proxy generate` writes a config by asking questions.

A config typed by hand is easy to get wrong: a misspelled section, a size with no region list, a missing required field. `generate` asks for every field of the sections you turn on, asks again when an answer can't be used, and only writes a config that passes [validate](#validating-a-config).

```shell
digitalocean-proxy generate --config digitalocean-proxy.yml
```

Example output, for a key that allows two firewalls and nothing else:

```text
Upstream API to forward to (empty for https://api.digitalocean.com):
Monthly price of 1 GB of volume storage in USD, used by budgets (empty for 0.10):
How long a pending change is remembered (empty for 1h):
Key name, used in logs: agent-1
Environment variable holding the value the agent sends as its token [DIGITALOCEAN_PROXY_KEY_AGENT_1]:
Environment variable holding the real DigitalOcean token of this key's team [DO_TOKEN_AGENT_1]:
Lookups are off: DO_TOKEN_AGENT_1 is not set, so regions, sizes and images are not checked against DigitalOcean.
Audit mode: log what would be rejected and forward it anyway? [y/N]:
Monthly budget in USD for Droplets, Kubernetes nodes and volumes (empty for none):
Allow Droplets? [y/N]:
Allow volumes? [y/N]:
Allow firewalls? [y/N]: y
Most firewalls (0 allows reads and deletes only): 2
Allow VPCs? [y/N]:
```

After the last section it shows the config and asks before writing it.

Example output:

```text
Add another key? [y/N]:

# yaml-language-server: $schema=https://raw.githubusercontent.com/josegonzalez/digitalocean-proxy/main/schema.json
keys:
  - name: agent-1
    key_env: DIGITALOCEAN_PROXY_KEY_AGENT_1
    token_env: DO_TOKEN_AGENT_1
    firewalls: {max: 2}

Write this to digitalocean-proxy.yml? [y/N]: y
Wrote digitalocean-proxy.yml.

Scopes for the DigitalOcean token of agent-1:
  account:read
  actions:read
  droplet:read
  firewall:create
  firewall:delete
  firewall:read
  firewall:update
  image:read
  regions:read
  sizes:read
  snapshot:read
Environment variables to set for agent-1:
  DIGITALOCEAN_PROXY_KEY_AGENT_1  the value the agent sends as its token
  DO_TOKEN_AGENT_1  the DigitalOcean token with the scopes above

Check the config with:
  digitalocean-proxy validate --config digitalocean-proxy.yml
```

| Flag | Default | Description |
| --- | --- | --- |
| `--config` | `digitalocean-proxy.yml` | The config file to write, or to add a key to. |

- A value in brackets is the default, used when the answer is empty. An optional field is left out of the config when its answer is empty.
- A list is typed on one line, separated by commas or spaces.
- One run can add several keys. A key's name, `key_env` and `token_env` can't repeat those of another key.
- When the config file exists, `generate` asks whether to add a key to it, overwrite it or cancel. A file that is not valid can only be overwritten.
- Adding a key keeps the comments of the existing file. Blank lines and the alignment of comments are not kept.
- Nothing is written until you confirm, and the file is replaced in one step.
- The scopes printed at the end are the ones [scopes](#token-scopes) prints for the new keys.
- `generate` needs a terminal. It fails when its input is not one, and with `--no-input`.
- `generate` always works on a file. When `DIGITALOCEAN_PROXY_CONFIG` is set it warns that `server` reads the variable and not the file.

### Checking answers against DigitalOcean

When the environment variable a key names as `token_env` is set, `generate` uses that token to fetch what DigitalOcean offers, and checks the regions, sizes, images, database engines and Kubernetes node sizes you type against it.

Without this, a mistyped slug such as `nyc33` makes a valid config that allows nothing.

```shell
export DO_TOKEN_AGENT_1="your-team-digitalocean-token"
digitalocean-proxy generate --config digitalocean-proxy.yml
```

Example output:

```text
Lookups are on: regions, sizes and images are checked against DigitalOcean with the token in DO_TOKEN_AGENT_1. Answer ? to list them.
Allow VPCs? [y/N]: y
Most VPCs, including the default VPC of each region (0 allows reads and deletes only): 2
Regions VPCs can be created in, comma-separated: nyc33
  Unknown region "nyc33", closest: nyc3.
Regions VPCs can be created in, comma-separated: nyc3
```

- An answer of `?` prints the list. Droplet sizes are listed with their monthly price.
- An image that DigitalOcean does not list is kept when you confirm it, because a policy can name any image. An image given as a number, such as a snapshot ID, is not checked.
- Each list is fetched on its own. When one can't be fetched, for example because the token lacks its scope, `generate` warns once and does not check those values.
- The lists are fetched from the config's `upstream`.

## Token scopes

`digitalocean-proxy scopes` prints the DigitalOcean token scopes each key's policy needs.

The real token behind a key should be able to do no more than the key's policy allows. With the exact list you can create that token with custom scopes instead of full access, so a mistake in the policy or in digitalocean-proxy is still stopped by DigitalOcean.

```shell
digitalocean-proxy scopes --config digitalocean-proxy.yml
```

Example output, for a key with `firewalls: {max: 2}`:

```text
agent-1:
  account:read
  actions:read
  droplet:read
  firewall:create
  firewall:delete
  firewall:read
  firewall:update
  image:read
  regions:read
  sizes:read
  snapshot:read
```

Select these under Custom Scopes when you create the token for the key's team in the DigitalOcean control panel.

| Flag | Default | Description |
| --- | --- | --- |
| `--config` | `digitalocean-proxy.yml` | The config file to read. |
| `--key` | all keys | Only print the scopes of the key with this name. |
| `--format` | `text` | `text` or `json`. |

- The config is read the same way `server` reads it, so `DIGITALOCEAN_PROXY_CONFIG` is used when it is set. No other environment variable is needed.
- The list has the scope DigitalOcean names for every request the policy lets through, and for the listings digitalocean-proxy makes itself to count what the team has.
- It also has the scopes DigitalOcean requires next to those. In the example, `droplet:read`, `image:read` and `snapshot:read` are there because DigitalOcean requires them for the always-allowed reads. digitalocean-proxy still refuses Droplet requests for that key.
- A section's options change the list. `ssh_keys: {access: read}` needs `ssh_key:read` only. A section with `max: 0` does not need its create scope, unless another allowed request uses it.
- A key with a budget and a `droplets`, `volumes` or `kubernetes` section also needs to read Droplets, volumes and sizes, because the budget counts all three.
- A key in [audit mode](#audit-mode) gets a warning. Its requests outside the policy are forwarded, and DigitalOcean refuses the ones that need a scope not in the list.
- The exit code is 1 when the config is not valid.

`--format json` writes the list to stdout for scripts:

```shell
digitalocean-proxy scopes --config digitalocean-proxy.yml --key agent-1 --format json
```

Example output:

```json
[
  {
    "key": "agent-1",
    "audit": false,
    "scopes": [
      "account:read",
      "actions:read",
      "droplet:read",
      "firewall:create",
      "firewall:delete",
      "firewall:read",
      "firewall:update",
      "image:read",
      "regions:read",
      "sizes:read",
      "snapshot:read"
    ]
  }
]
```

## Validating a config

`digitalocean-proxy validate` checks a config without starting the server.

Starting the server is otherwise the only check of a config written by hand, and it needs the environment variables of every key. `validate` needs none of them, so it can run in CI or on a machine that holds no tokens.

```shell
digitalocean-proxy validate --config digitalocean-proxy.yml
```

Example output:

```text
digitalocean-proxy.yml is valid
```

A config with problems lists every one of them.

Example output:

```text
digitalocean-proxy.yml is not valid:
  keys[0].firewall: unknown field
  keys[0].projects.max: is required
```

| Flag | Default | Description |
| --- | --- | --- |
| `--config` | `digitalocean-proxy.yml` | The config file to check. |
| `--env` | off | Also check the environment variables the keys name. |
| `--format` | `text` | `text` or `json`. |

- The config is read the same way `server` reads it, so `DIGITALOCEAN_PROXY_CONFIG` is checked when it is set. See [Where the config comes from](#where-the-config-comes-from).
- The config is checked against the [JSON schema](#json-schema) first. The rules a schema can't express are checked once it passes: unique key names, no two volume classes with the same `max_size_gb`, a `regions`, `images` or `engines` list for every size and class, a valid `upstream` and a positive `pending_timeout`.
- A value must have the type the schema gives it. `audit: "yes"` and `name: 1` are problems.
- `--env` reports an environment variable that is missing or empty, and two keys that share a key value or a real token.
- The exit code is 0 when the config is valid and 1 when it is not.
- `server` runs the same checks at startup, with the environment variables, and also lists every problem.

`--format json` writes the result to stdout for scripts:

```shell
digitalocean-proxy validate --config digitalocean-proxy.yml --format json
```

Example output:

```json
{
  "valid": false,
  "problems": [
    {
      "path": "keys[0].firewall",
      "message": "unknown field"
    },
    {
      "path": "keys[0].projects.max",
      "message": "is required"
    }
  ]
}
```

- `path` is empty for a problem that is not at one place in the config, such as a config file that can't be read.

## JSON schema

`digitalocean-proxy schema` prints the JSON schema of the config.

With the schema, an editor completes field names, shows what each field does and marks mistakes while you type.

```shell
digitalocean-proxy schema --output schema.json
```

The schema of the `main` branch is published at `https://raw.githubusercontent.com/josegonzalez/digitalocean-proxy/main/schema.json`. An editor that uses yaml-language-server picks it up from a comment on the first line of the config:

```yaml
# yaml-language-server: $schema=https://raw.githubusercontent.com/josegonzalez/digitalocean-proxy/main/schema.json
keys:
  - name: agent-1
    key_env: DIGITALOCEAN_PROXY_KEY_AGENT_1
    token_env: DO_TOKEN_AGENT_1
    firewalls: {max: 2}
```

- `--output` defaults to `-`, which writes to stdout.
- The schema is generated from the code that loads the config, so the output of `schema` always matches the digitalocean-proxy that printed it. The published copy matches `main`.
- The schema covers the shape of a config: field names, types, required fields, minimums, empty lists and maps, and allowed values. Use [validate](#validating-a-config) for the rules beyond that.

## Requests and responses

An agent sends its key the way it would send a DigitalOcean token, in `Authorization: Bearer <key>`. A request outside the policy is answered in DigitalOcean's own error format, so Terraform shows the reason.

Rejections are never 429 or 5xx, because the Terraform provider retries those and the run would hang instead of failing.

```shell
curl -H "Authorization: Bearer $DIGITALOCEAN_PROXY_KEY_AGENT_1" http://localhost:5000/v2/apps
```

Example output:

```json
{"id":"forbidden","message":"digitalocean-proxy: GET /v2/apps is not allowed"}
```

| Status | `id` | When |
| --- | --- | --- |
| 401 | `unauthorized` | The key is unknown. |
| 403 | `forbidden` | The action is not allowed, or the path is not in plain form: percent-encoding, `//`, a `.` or `..` segment, or a trailing slash. |
| 413 | `request_too_large` | The body is over 1 MB. |
| 422 | `unprocessable_entity` | A value is outside the policy, a limit is reached, or the body has an unknown field. |
| 502 | `lookup_failed` | A count or listing digitalocean-proxy needed from DigitalOcean failed. Nothing was forwarded. |
| 502 | `upstream_error` | DigitalOcean could not be reached. |
| 504 | `upstream_timeout` | DigitalOcean did not answer within 60 seconds. |

- Bodies that digitalocean-proxy checks must be `application/json`. Unknown fields are rejected, because a field it does not know could change what the request does.
- `GET /healthz` needs no key and returns 200.

Each request writes one decision line to the log.

Example output:

```json
{"level":"info","key":"agent-1","method":"GET","path":"/v2/apps","decision":"reject","reason":"GET /v2/apps is not allowed","upstream_status":0,"message":"decision"}
```

- `decision` is `allow`, `reject` or `would_reject`.
- `upstream_status` is DigitalOcean's status, or 0 when nothing was forwarded.
- The real line also carries the host, a timestamp and the caller.
- Keys and tokens are never logged.

## What is blocked

Some routes are blocked even when their section is present, because digitalocean-proxy can't hold a limit on them or the Terraform provider does not use them.

- Bulk Droplet deletes and actions by tag, Droplet autoscale pools and Droplet backup listings
- Database read replicas, log sinks, schema registry, online migration and vector databases
- The Kubernetes registry integration, node recycle, single node delete and selective destroy
- The load balancer `/droplets` and `/forwarding_rules` sub-routes
- Certificates other than reads, the container registry, App Platform, CDN and everything else not on this page
- Spaces, which uses a separate S3 endpoint and does not go through digitalocean-proxy

## Worked example

A policy for a setup with ten Droplets of two sizes, six volumes of two sizes, one firewall and a shared tag:

```yaml
keys:
  - name: agent-1
    key_env: DIGITALOCEAN_PROXY_KEY_AGENT_1
    token_env: DO_TOKEN_AGENT_1
    droplets:
      regions: [nyc3]
      images: [ubuntu-26-04-x64]
      sizes:
        s-2vcpu-4gb: {max: 8}
        s-4vcpu-8gb: {max: 2}
    volumes:
      regions: [nyc3]
      classes:
        - {max_size_gb: 250, max: 4}
        - {max_size_gb: 500, max: 2}
      region_limits:
        nyc3: {max_total_gb: 2000}
    firewalls: {max: 1}
    ssh_keys: {access: read}
    tags: {access: write}
```

- The Droplet limits match the setup exactly, so a resize has no free slot to move into. Raise a size's `max` by one if the agent needs to resize.
- `ssh_keys` is read-only: the agent names an existing key and can't add one.
- `tags` is `write` so Terraform can create the shared tag and apply it.

## See also

- [Terraform](terraform.md) - pointing the DigitalOcean provider at digitalocean-proxy, and which resources each section supports
- [Deployment](deployment.md) - where to run digitalocean-proxy and what else to cap
- [Dokku](dokku.md#the-vars-file) - passing this config to a Dokku app through `DIGITALOCEAN_PROXY_CONFIG`
