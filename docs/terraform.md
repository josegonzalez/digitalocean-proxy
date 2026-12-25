# Using Terraform with digitalocean-proxy

## Provider setup

Point the DigitalOcean provider at the proxy and use the proxy key as the token:

```hcl
provider "digitalocean" {
  api_endpoint = "https://digitalocean-proxy.example.com"
  token        = var.digitalocean_proxy_key
}
```

The same can be done with environment variables:

```shell
export DIGITALOCEAN_API_URL=https://digitalocean-proxy.example.com
export DIGITALOCEAN_TOKEN=<proxy key>
```

The agent never sees the real DigitalOcean token.

## Supported resources

Each resource needs its section in the key's policy. See [configuration](configuration.md).

| Policy section | Terraform resources and data sources |
| --- | --- |
| `droplets` | `digitalocean_droplet` |
| `volumes` | `digitalocean_volume`, `digitalocean_volume_attachment` |
| `firewalls` | `digitalocean_firewall` |
| `vpcs` | `digitalocean_vpc` |
| `domains` | `digitalocean_domain`, `digitalocean_record` |
| `reserved_ips` | `digitalocean_reserved_ip`, `digitalocean_reserved_ip_assignment`, and the `floating_ip` equivalents |
| `ssh_keys` | `digitalocean_ssh_key` |
| `tags` | `digitalocean_tag` |
| `load_balancers` | `digitalocean_loadbalancer` |
| `projects` | `digitalocean_project`, `digitalocean_project_resources` |
| `snapshots` | `digitalocean_droplet_snapshot`, `digitalocean_volume_snapshot` |
| `databases` | `digitalocean_database_cluster`, `digitalocean_database_db`, `digitalocean_database_user`, `digitalocean_database_connection_pool`, `digitalocean_database_firewall`, `digitalocean_database_kafka_topic` |
| `kubernetes` | `digitalocean_kubernetes_cluster`, `digitalocean_kubernetes_node_pool` |

Account, size, region, image and action reads are always allowed.

## Unsupported arguments

- `registry_integration` on a Kubernetes cluster
- database replicas (`digitalocean_database_replica`)
- volumes created from a snapshot (`snapshot_id`)
- a reserved IP created with `droplet_id`. Create it by `region` and assign it.
- Spaces resources, which use a separate endpoint

## Things to set

- A Kubernetes cluster must set `ha = false`, unless the key's policy has `ha: true`.
- Database, user, connection pool and topic names must match `[A-Za-z0-9._-]+`.
- A Droplet resize holds a slot in both the old and the new size until DigitalOcean lists the new size, so a per-size limit needs room for it.

## Errors

A request outside the policy fails the Terraform run with an error that starts with `digitalocean-proxy:` and says which limit or rule it hit. These are 403 and 422 responses, which the provider does not retry.
