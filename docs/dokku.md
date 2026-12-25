# Deploying to Dokku with docket

[docket](https://github.com/dokku/docket) applies the recipe in `deploy/dokku/tasks.yml` to a Dokku server. One `docket apply` installs the letsencrypt plugin, creates the app, sets its config and secrets, sets the domain and port, deploys from git and turns on TLS.

## Requirements

- Dokku 0.38.31 or newer
- dokku-letsencrypt 0.25.2 or newer. The recipe installs the plugin when it is missing.
- SSH access to the server as a user that can run `dokku`
- docket on your machine: `brew install dokku/repo/docket`
- a DNS record for the domain that points at the server
- the repository reachable from the server. `git:sync` needs a public repository, or a `dokku_git_auth` task added to the recipe for a private one.

## The vars file

docket does not upload files and its inputs can't read environment variables, so the config and the secrets go in a vars file. Keep it out of the repository and make it readable only by you:

```shell
chmod 600 digitalocean-proxy.vars.yml
```

```yaml
domain: digitalocean-proxy.example.com
letsencrypt_email: admin@example.com
proxy_key_agent_1: <a long random value>
do_token_agent_1: <the team's DigitalOcean token>
config: |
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

`config` is the digitalocean-proxy config, as described in [configuration](configuration.md). The recipe puts it in the app's `DIGITALOCEAN_PROXY_CONFIG` environment variable.

Other inputs have defaults: `app` (`digitalocean-proxy`), `repo` and `git_ref` (`main`).

## Applying

```shell
DOKKU_HOST=dokku@<server> docket apply --tasks deploy/dokku/tasks.yml --vars-file digitalocean-proxy.vars.yml
```

On a new server run `apply` first. `plan` can fail on the two letsencrypt tasks while the plugin is not installed yet. On later runs, preview with:

```shell
DOKKU_HOST=dokku@<server> docket plan --tasks deploy/dokku/tasks.yml --vars-file digitalocean-proxy.vars.yml
```

## Changing limits

Edit `config` in the vars file and apply again. The app restarts with the new value.

## Updating digitalocean-proxy

`docket apply` does not pick up new commits, because the git sync task only compares the repository and the branch name. To deploy a newer commit:

```shell
ssh dokku@<server> git:sync --build digitalocean-proxy https://github.com/josegonzalez/digitalocean-proxy.git main
```

## Adding a key

The recipe is written for a config with one key named `agent-1`. For each further key:

1. Add the key to `config`, with its own `key_env` and `token_env`.
2. Add two inputs to the recipe, both `required: true` and `sensitive: true`.
3. Add two lines under `dokku_config`, named after the key's `key_env` and `token_env`.
4. Add the two values to the vars file.

## Pointing Terraform at it

```hcl
provider "digitalocean" {
  api_endpoint = "https://digitalocean-proxy.example.com"
  token        = var.digitalocean_proxy_key
}
```

See [Terraform](terraform.md).

## Keep the agent away from the server

The Dokku server and the vars file both hold the real tokens. The agent must not have access to either. See [deployment](deployment.md).
