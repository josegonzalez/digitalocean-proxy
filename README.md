# digitalocean-proxy

A limiting proxy for the DigitalOcean API.

DigitalOcean can't cap the number, kind or cost of resources per API token. digitalocean-proxy sits between Terraform and `api.digitalocean.com`. An agent points Terraform at it and uses a key it issued as the token. digitalocean-proxy looks up that key's policy, rejects anything outside it, and forwards the rest with the real DigitalOcean token.

- Each key maps to its own DigitalOcean team, with its own real token and limits.
- There is no database. Counts come from asking DigitalOcean what the team has.
- Anything not in a key's policy is blocked, reads included.
- Limits cover Droplets per size, volumes by size class and region, firewalls, VPCs, domains, reserved IPs, SSH keys, tags, load balancers, projects, snapshots, managed databases and Kubernetes.
- A monthly dollar budget per key is optional.
- A key can be put in audit mode, which logs would-be rejections and forwards anyway.

## Usage

Write a config. `digitalocean-proxy generate` asks for each field and writes the file:

```shell
digitalocean-proxy generate --config digitalocean-proxy.yml
```

Or write it by hand. `digitalocean-proxy.example.yml` shows every section; this one allows two small Droplets:

```yaml
keys:
  - name: agent-1
    key_env: DIGITALOCEAN_PROXY_KEY_AGENT_1
    token_env: DO_TOKEN_AGENT_1
    droplets:
      regions: [nyc3]
      images: [ubuntu-24-04-x64]
      sizes:
        s-1vcpu-1gb: {max: 2}
```

Check the config. This needs no environment variables:

```shell
digitalocean-proxy validate --config digitalocean-proxy.yml
```

Print the scopes the real DigitalOcean token of each key needs, and create the token with those:

```shell
digitalocean-proxy scopes --config digitalocean-proxy.yml
```

Start digitalocean-proxy:

```shell
export DIGITALOCEAN_PROXY_KEY_AGENT_1="$(openssl rand -hex 32)"
export DO_TOKEN_AGENT_1="your-team-digitalocean-token"
digitalocean-proxy server --config digitalocean-proxy.yml
```

Point Terraform at it:

```shell
export DIGITALOCEAN_API_URL=http://localhost:5000
export DIGITALOCEAN_TOKEN="$DIGITALOCEAN_PROXY_KEY_AGENT_1"
terraform apply
```

## Documentation

- [Configuration](docs/configuration.md) - every config field, the limits, pending changes, budget, audit mode, generating a config, token scopes, validating a config and the JSON schema
- [Terraform](docs/terraform.md) - provider setup, supported resources and unsupported arguments
- [Deployment](docs/deployment.md) - where to run digitalocean-proxy and what else to cap
- [Dokku](docs/dokku.md) - deploying to a Dokku server with docket

## Development

```shell
make build
make vet
make test
make lint
```

`schema.json` is generated from the config structs. After changing them, regenerate it:

```shell
make schema
```
