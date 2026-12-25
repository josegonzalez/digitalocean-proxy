# Documentation

digitalocean-proxy is a limiting proxy for the DigitalOcean API. It sits between Terraform and DigitalOcean, and rejects any request outside the policy of the key that sent it.

These docs assume you are comfortable with Terraform, DigitalOcean and the command line, but new to putting limits on what an API token can create.

## Where to start

Read [Configuration](configuration.md) first. The other pages refer back to it.

- [Configuration](configuration.md) - every config field, the limits, pending changes, budget, audit mode, generating a config, token scopes, validating a config and the JSON schema
- [Terraform](terraform.md) - provider setup, supported resources and unsupported arguments
- [Deployment](deployment.md) - where to run digitalocean-proxy and what else to cap
- [Dokku](dokku.md) - deploying to a Dokku server with docket
