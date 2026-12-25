# digitalocean-proxy

A limiting proxy for the DigitalOcean API.

DigitalOcean can't cap the number, kind or cost of resources per API token. digitalocean-proxy sits between Terraform and `api.digitalocean.com`. An agent points Terraform at the proxy and uses a proxy-issued key as its token. The proxy looks up that key's policy, rejects anything outside it, and forwards the rest with the real DigitalOcean token.

- Each key maps to its own DigitalOcean team, with its own real token and limits.
- There is no database. Counts come from asking DigitalOcean what the team has.
- Anything not in a key's policy is blocked, reads included.
- Limits cover Droplets per size, volumes by size class and region, firewalls, VPCs, domains, reserved IPs, SSH keys, tags, load balancers, projects, snapshots, managed databases and Kubernetes.
- A monthly dollar budget per key is optional.
- A key can be put in audit mode, which logs would-be rejections and forwards anyway.

## Usage

```shell
export DIGITALOCEAN_PROXY_KEY_AGENT_1=<a long random value>
export DO_TOKEN_AGENT_1=<the team's DigitalOcean token>
digitalocean-proxy server --config digitalocean-proxy.yml
```

See `digitalocean-proxy.example.yml` for a config, and point Terraform at the proxy:

```hcl
provider "digitalocean" {
  api_endpoint = "http://localhost:5000"
  token        = var.digitalocean_proxy_key
}
```

## Documentation

- [Configuration](docs/configuration.md)
- [Terraform](docs/terraform.md)
- [Deployment](docs/deployment.md)
- [Dokku](docs/dokku.md)

## Development

```shell
make build
make vet
make test
make lint
```
