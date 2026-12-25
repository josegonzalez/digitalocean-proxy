# Configuration

digitalocean-proxy reads one YAML file. Secrets are not in the file: each key names the environment variables that hold them.

## Where the config comes from

- `digitalocean-proxy server --config <path>` reads a file. The default path is `digitalocean-proxy.yml`.
- When the `DIGITALOCEAN_PROXY_CONFIG` environment variable is set and not empty, its value is the YAML config and no file is read.
- Setting `DIGITALOCEAN_PROXY_CONFIG` and passing `--config` explicitly is a startup error.

The server listens on the port in `PORT`, 5000 by default.

## Example

```yaml
upstream: https://api.digitalocean.com    # optional
volume_price_per_gb_usd: 0.10             # optional, default 0.10, only used by budgets
pending_timeout: 1h                       # optional, default 1h
keys:
  - name: agent-1
    key_env: DIGITALOCEAN_PROXY_KEY_AGENT_1         # value the agent sends as its token
    token_env: DO_TOKEN_AGENT_1           # real token for this key's DigitalOcean team
    audit: false                          # optional, default false
    budget_monthly_usd: 40                # optional
    droplets:
      max: 3                              # optional overall cap
      regions: [nyc3]                     # optional default for the sizes below
      images: [ubuntu-24-04-x64]          # optional default for the sizes below
      backups: false                      # optional, default false
      sizes:
        s-1vcpu-1gb: {max: 2}
        s-1vcpu-2gb: {max: 1, regions: [nyc3], images: [ubuntu-24-04-x64]}
    volumes:
      max: 3                              # optional overall cap
      regions: [nyc3]                     # optional default for the classes below
      classes:
        - {max_size_gb: 50, max: 2}
        - {max_size_gb: 100, max: 1, regions: [nyc3]}
      region_limits:                      # optional
        nyc3: {max_total_gb: 150}
    firewalls: {max: 2}
    vpcs: {max: 2, regions: [nyc3]}
    domains: {max: 1, names: [agents.example.com]}
    reserved_ips: {max: 1, regions: [nyc3]}
    ssh_keys: {access: read}
    tags: {access: write}
    load_balancers: {max: 1, max_size_unit: 2, regions: [nyc3], types: [REGIONAL]}
    projects: {max: 2}
    snapshots: {max_droplet: 2, max_volume: 2}
    databases:
      max: 1                              # optional overall cluster cap
      engines: [pg]                       # optional default for the sizes below
      regions: [nyc3]                     # optional default for the sizes below
      max_storage_mib: 61440              # optional
      sizes:
        db-s-1vcpu-1gb: {max: 2}          # nodes of that size, across clusters
    kubernetes:
      max: 1                              # clusters
      regions: [nyc3]
      ha: false                           # optional, default false
      node_sizes:
        s-2vcpu-4gb: {max: 3}             # nodes of that size, across pools and clusters
```

## Keys

Each key maps an agent to its own DigitalOcean team.

- `name`: used in logs. Must be unique.
- `key_env`: the environment variable holding the value the agent sends as its API token.
- `token_env`: the environment variable holding the real DigitalOcean token for this key's team.
- `audit`: see [Audit mode](#audit-mode).
- `budget_monthly_usd`: see [Budget](#budget).

Two keys can't share a key value or a real token. Each key needs its own team, because limits are counted by asking DigitalOcean what the team has.

## General rules

- A resource section that is absent is fully blocked, reads included.
- Anything not listed in this document is blocked.
- Fields marked optional in the example are optional. Every other field of a present section is required, except `domains`, which needs at least one of `max` and `names`.
- A missing required field, an empty list, an empty map or an unknown field is a startup error.
- `max: 0` on a section allows reads and deletes but no creates. Negative numbers are a startup error.
- Per-size and per-class entries (`droplets.sizes`, `volumes.classes`, `databases.sizes`, `kubernetes.node_sizes`) need a `max` of at least 1. An entry without its own `regions`, `images` or `engines` uses the section's default list. If neither sets one, it is a startup error. A size that is not listed is not allowed.
- `budget_monthly_usd` and `volume_price_per_gb_usd` must be greater than 0 when set. `pending_timeout` must be a positive duration.
- Startup also fails when an environment variable named by a key is missing or empty.

## Sections

### droplets

- A create must name a listed size, and a region and image from that size's lists.
- `sizes.<size>.max` caps how many Droplets of that size exist. `max` caps all Droplets, including ones whose size is not listed. Droplets count whatever their power state.
- A resize must target a listed size, and the Droplet's region must be in that size's `regions`.
- A rebuild's image must be in the `images` of the Droplet's current size.
- Image lists are checked on create and rebuild only. A resize does not check the Droplet's image, because DigitalOcean can move an image name to a new image, leaving an existing Droplet with no image name.
- An image given as a number, such as a snapshot ID, is compared as text and is rejected unless listed.
- `backups: true` allows `backups`, `backup_policy` and the backup actions. It applies to all sizes.
- Allowed actions: `power_on`, `power_off`, `shutdown`, `reboot`, `power_cycle`, `rename`, `enable_ipv6`, `enable_private_networking`, `disable_backups`, `resize`, `rebuild`, and `snapshot` when the key has a `snapshots` section.

### volumes

- A volume counts in the class with the smallest `max_size_gb` that is at least its size. A small volume does not spill into a larger class when its own class is full.
- `classes[].max` caps the volumes in that class. `max` caps all volumes.
- `region_limits.<region>.max_total_gb` caps the total size of volumes in that region.
- Existing volumes larger than every class count toward `max` and region totals only.
- Volumes can't be created from a snapshot.
- Allowed actions: `attach`, `detach`, `resize`.

### firewalls, vpcs, domains, reserved_ips

- `firewalls.max` caps firewalls. Firewalls have no region in DigitalOcean.
- `vpcs.max` includes the default VPC DigitalOcean creates per region. `vpcs.regions` is the region allowlist.
- `domains.max` caps domains. `domains.names`, when set, is the allowlist for creating domains and for every path that names a domain, records included.
- `reserved_ips.max` and `reserved_ips.regions` apply to reserved IPs, also under their old name, floating IPs. A reserved IP is created by region, not by Droplet.

### ssh_keys, tags

`access: read` allows reads. `access: write` also allows create, update and delete. Tags named inside another resource's body are passed through whatever the `tags` section says.

### load_balancers

- `max` caps load balancers. `regions` and `types` are allowlists. `types` values are `REGIONAL`, `REGIONAL_NETWORK` and `GLOBAL`.
- `max_size_unit` caps the size. The old size names count as `lb-small` 1, `lb-medium` 3 and `lb-large` 6.
- The section also allows reading certificates.

### projects

`max` caps projects and includes the team's default project.

### snapshots

`max_droplet` and `max_volume` cap Droplet and volume snapshots. A snapshot can't be used as a Droplet image unless its ID is in a size's `images`.

### databases

- `sizes.<size>.max` caps the nodes of that size across clusters. `max` caps clusters.
- A create must name a listed size, and an engine and region from that size's lists.
- A resize must name `size` and `num_nodes`. A migrate must target a region in the lists of the cluster's size.
- `storage_size_mib` is only allowed when `max_storage_mib` is set, and up to that value. Storage autoscaling must be off.
- Databases can't be created from a backup.
- Database, user, pool and topic names in paths must match `[A-Za-z0-9._-]+`.

### kubernetes

- `max` caps clusters. `regions` is the region allowlist.
- `node_sizes.<size>.max` caps the nodes of that size across pools and clusters. An autoscaling pool counts as the largest of its `max_nodes`, `min_nodes` and `count`.
- Unless `ha: true`, a cluster create must say `ha: false`. DigitalOcean turns it on by default for newer versions when it is left out.
- Worker nodes are Droplets. With a `kubernetes` section they are left out of the Droplet counts and budget, and Droplet actions and deletes on them are refused.

## Pending changes

Some changes are asynchronous, so DigitalOcean can keep listing the old value for a while. The proxy remembers the changes it forwarded: Droplet resizes, volume resizes, database resizes and migrations, and node pool updates.

- Until DigitalOcean lists the new value, the resource counts at both its listed and its requested value. A Droplet being resized holds a slot in both sizes, and a volume being resized holds a slot in both classes.
- A change is remembered unless DigitalOcean answers it with a 4xx status. A server error, a timeout or a dropped connection counts as "may have happened".
- A requested value is forgotten when the listing reports it, when the resource is no longer listed, or `pending_timeout` after it was recorded.

Consequences of the timeout:

- A change DigitalOcean accepts and then fails keeps holding its extra slot until the timeout.
- So does a requested value that a later change replaced before DigitalOcean listed it. A Droplet resized from `a` to `b` and straight back holds a `b` slot. A pool scaled 2 to 5 to 1 counts as 5.
- A change still running after the timeout is no longer counted twice.

Per-size limits therefore need headroom for resizes.

Droplet snapshots are also asynchronous. The proxy keeps a floor: each forwarded snapshot action raises it, an accepted delete of a Droplet snapshot lowers it, and it expires after `pending_timeout`. The snapshot count used for the limit is the larger of the listed count and the floor.

Pending changes and the snapshot floor are kept in memory and are lost on restart.

## Budget

`budget_monthly_usd` caps an estimate of the team's monthly run rate:

- Droplets at their size's monthly price
- Kubernetes nodes at their size's monthly price
- volumes at `volume_price_per_gb_usd` per GB

A change is rejected only when it adds cost and the result would be over the budget. A downsize is never rejected by the budget. Prices come from DigitalOcean's size list and are cached for an hour. A size that is not in that list is rejected.

This is an estimate of run rate, not the bill. It does not cover load balancers, databases, snapshots, backups, reserved IPs, the Kubernetes control plane or bandwidth.

## Audit mode

A key with `audit: true` logs what it would have rejected as `would_reject` and forwards the request anyway. Use it to try a policy against a real Terraform run before enforcing it. The proxy logs a warning at startup for each key in audit mode.

- An unknown key, a malformed path and an oversized body are still refused.
- Pending changes and the snapshot floor are tracked as in normal mode.

## Requests and responses

- The agent's key goes in `Authorization: Bearer <key>`. An unknown key gets 401.
- A request outside the policy gets 403 when the action is not allowed and 422 when a value is outside the policy. The body is in DigitalOcean's error format, `{"id": "...", "message": "digitalocean-proxy: <reason>"}`.
- A path that is not in plain form (percent-encoding, `//`, `.` or `..` segments, a trailing slash) gets 403.
- A body over 1 MB gets 413.
- When a lookup the proxy needs fails, the request gets 502 and nothing is forwarded.
- When DigitalOcean can't be reached the request gets 502, and 504 when it does not answer within 60 seconds.
- Bodies the proxy checks must be `application/json`. Unknown fields are rejected.
- `GET /healthz` needs no key and returns 200.

Each request writes one decision line to the log with the key name, method, path, decision (`allow`, `reject` or `would_reject`), reason and upstream status. Keys and tokens are never logged.

## Blocked in this version

- Bulk Droplet deletes and actions by tag, Droplet autoscale pools and Droplet backup listings
- Database read replicas, log sinks, schema registry, online migration and vector databases
- The Kubernetes registry integration, node recycle, single node delete and selective destroy
- Load balancer `/droplets` and `/forwarding_rules` sub-routes
- Certificates other than reads, container registry, App Platform, CDN and everything else not listed here
- Spaces, which uses a separate S3 endpoint and does not go through the proxy

## What a Kubernetes cluster creates outside the proxy

A running cluster creates load balancers and volumes on its own, for Services and persistent volumes, without going through the proxy. They show up in the proxy's counts but can't be refused. Surge upgrades add temporary nodes. Use DigitalOcean's team resource limits as the cap for these.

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
