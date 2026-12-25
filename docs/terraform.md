# Terraform

digitalocean-proxy is built to sit between the DigitalOcean Terraform provider and the DigitalOcean API. This page covers pointing the provider at it, which resources work, and what to change in a Terraform config.

## Provider setup

Point the provider at digitalocean-proxy with `api_endpoint`, and use the key digitalocean-proxy issued as the token.

The agent running Terraform never holds the real DigitalOcean token. It can't go around the limits by calling the DigitalOcean API directly, because the only credential it has is one DigitalOcean does not accept.

```hcl
terraform {
  required_providers {
    digitalocean = {
      source = "digitalocean/digitalocean"
    }
  }
}

variable "digitalocean_proxy_key" {
  type      = string
  sensitive = true
}

provider "digitalocean" {
  api_endpoint = "https://digitalocean-proxy.example.com"
  token        = var.digitalocean_proxy_key
}

resource "digitalocean_droplet" "web" {
  name   = "web-1"
  size   = "s-1vcpu-1gb"
  region = "nyc3"
  image  = "ubuntu-24-04-x64"
}
```

The same can be done with environment variables, which leaves the Terraform config unchanged:

```shell
export DIGITALOCEAN_API_URL=https://digitalocean-proxy.example.com
export DIGITALOCEAN_TOKEN="$DIGITALOCEAN_PROXY_KEY_AGENT_1"
terraform apply
```

- `api_endpoint` is the base URL, without `/v2`.
- The Droplet above needs a `droplets` section that lists `s-1vcpu-1gb` with `nyc3` and `ubuntu-24-04-x64`. See [Droplets](configuration.md#droplets).

## Supported resources

Each Terraform resource needs its section in the key's policy. A resource whose section is absent fails on its first request, reads included.

| Policy section | Terraform resources |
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

- Account, size, region, image and action reads are always allowed, so data sources for those work with any policy.
- Changing the tags of an existing resource needs `tags: {access: write}`, because the provider does it through the tags API.

## Unsupported arguments

Some arguments are refused whatever the policy says, because digitalocean-proxy can't hold a limit on what they create.

| Argument or resource | What to do instead |
| --- | --- |
| `registry_integration` on a Kubernetes cluster | Leave it out. The registry routes are blocked. |
| `digitalocean_database_replica` | None. Read replicas are blocked in this version. |
| `snapshot_id` on a volume | Create an empty volume. Volumes can't be created from a snapshot. |
| `droplet_id` on a reserved IP | Create the reserved IP with `region`, then assign it with `digitalocean_reserved_ip_assignment`. |
| Spaces resources | None. Spaces uses a separate endpoint that does not go through digitalocean-proxy. |

## Kubernetes clusters must set ha

A Kubernetes cluster must set `ha = false`, unless the key's policy has `ha: true`.

When the argument is left out, DigitalOcean turns the high-availability control plane on by default for newer versions. digitalocean-proxy rejects a create that leaves it out, so the cluster can't come up with a billed feature the policy did not allow.

```hcl
data "digitalocean_kubernetes_versions" "current" {}

resource "digitalocean_kubernetes_cluster" "main" {
  name    = "main"
  region  = "nyc3"
  version = data.digitalocean_kubernetes_versions.current.latest_version
  ha      = false

  node_pool {
    name       = "workers"
    size       = "s-2vcpu-4gb"
    node_count = 2
  }
}
```

- An autoscaling pool counts at its largest possible size against the node size's limit. See [Kubernetes](configuration.md#kubernetes).

## Resizes need a free slot

A Droplet resize holds a slot in both the old and the new size until DigitalOcean lists the new size.

A policy that allows exactly the Droplets you have leaves no slot to resize into, and the resize fails with a limit error. Give a per-size limit room for the resizes you expect. See [Pending changes](configuration.md#pending-changes).

## Errors

A request outside the policy fails the Terraform run. The provider's error includes a message from digitalocean-proxy that says which limit or rule the request hit.

These are 403 and 422 responses, which the provider does not retry, so the run fails at once.

The response body behind the error looks like this:

```json
{"id":"forbidden","message":"digitalocean-proxy: GET /v2/apps is not allowed"}
```

- A message that starts with `digitalocean-proxy:` came from the policy, not from DigitalOcean.
- To see every rejection of a run without failing it, put the key in [audit mode](configuration.md#audit-mode).

## See also

- [Configuration](configuration.md) - the policy sections and what each limit means
- [Configuration: what is blocked](configuration.md#what-is-blocked) - the routes that are refused in every policy
- [Deployment](deployment.md) - where to run digitalocean-proxy
