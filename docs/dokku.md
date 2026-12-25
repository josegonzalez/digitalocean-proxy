# Dokku

digitalocean-proxy ships a [docket](https://github.com/dokku/docket) recipe, `deploy/dokku/tasks.yml`, that deploys it to a Dokku server.

## What the recipe does

One `docket apply` takes a server from nothing to a running digitalocean-proxy with TLS.

Doing the same by hand is nine separate `dokku` commands, and the recipe can be applied again to bring a server back in line after someone changes it.

```shell
DOKKU_HOST=dokku@dokku.example.com docket apply --tasks deploy/dokku/tasks.yml --vars-file digitalocean-proxy.vars.yml
```

The recipe, in order:

1. installs the letsencrypt plugin
2. creates the app
3. selects the Dockerfile builder
4. sets the config and the secrets as environment variables
5. sets the domain
6. maps port 80 to the app's port 5000
7. sets the Let's Encrypt email
8. deploys from git
9. turns on TLS

## Requirements

- Dokku 0.38.31 or newer
- dokku-letsencrypt 0.25.2 or newer. The recipe installs the plugin when it is missing.
- SSH access to the server as a user that can run `dokku`
- A DNS record for the domain that points at the server. Let's Encrypt needs it to issue the certificate.
- A repository the server can reach. `git:sync` needs a public repository, or a `dokku_git_auth` task added to the recipe for a private one.
- docket on your machine:

```shell
brew install dokku/repo/docket
```

## The vars file

The vars file holds everything specific to your install: the domain, the secrets and the digitalocean-proxy config.

docket does not upload files, and its inputs can't read environment variables. So the config can't be a file on the server, and the secrets can't come from your shell. Both go in a vars file, and the recipe puts the config in the app's `DIGITALOCEAN_PROXY_CONFIG` environment variable.

Save this as `digitalocean-proxy.vars.yml`:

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

The file holds the real DigitalOcean token. Keep it out of the repository and make it readable only by you:

```shell
chmod 600 digitalocean-proxy.vars.yml
```

| Input | Required | Default | Description |
| --- | --- | --- | --- |
| `domain` | yes | | The domain digitalocean-proxy is served on. |
| `letsencrypt_email` | yes | | The email address for the Let's Encrypt account. |
| `proxy_key_agent_1` | yes | | The key the agent sends as its token. |
| `do_token_agent_1` | yes | | The real DigitalOcean token for the agent's team. |
| `config` | yes | | The digitalocean-proxy config, as described in [Configuration](configuration.md). |
| `app` | no | `digitalocean-proxy` | The Dokku app name. |
| `repo` | no | `https://github.com/josegonzalez/digitalocean-proxy.git` | The git repository to deploy. |
| `git_ref` | no | `main` | The branch to deploy. |

## Applying

Run `apply` to deploy, and `plan` to preview what `apply` would change.

On a new server, run `apply` first. `plan` can fail on the two letsencrypt tasks while the plugin is not installed yet.

```shell
DOKKU_HOST=dokku@dokku.example.com docket apply --tasks deploy/dokku/tasks.yml --vars-file digitalocean-proxy.vars.yml
```

On later runs, preview first:

```shell
DOKKU_HOST=dokku@dokku.example.com docket plan --tasks deploy/dokku/tasks.yml --vars-file digitalocean-proxy.vars.yml
```

Then check that it is up:

```shell
curl https://digitalocean-proxy.example.com/healthz
```

Example output:

```json
{"status":"ok"}
```

## Changing limits

To change a policy, edit `config` in the vars file and apply again. The app restarts with the new value.

```shell
DOKKU_HOST=dokku@dokku.example.com docket apply --tasks deploy/dokku/tasks.yml --vars-file digitalocean-proxy.vars.yml
```

- A restart loses the pending changes and the snapshot floor. See [Pending changes](configuration.md#pending-changes).

## Updating digitalocean-proxy

`docket apply` does not deploy new commits. Deploy them with `git:sync` on the server.

The recipe's git sync task only compares the repository URL and the branch name. Both are unchanged when the branch has new commits, so the task reports nothing to do.

```shell
ssh dokku@dokku.example.com git:sync --build digitalocean-proxy https://github.com/josegonzalez/digitalocean-proxy.git main
```

## Adding a key

The recipe is written for a config with one key named `agent-1`. Each further key needs its secrets passed through the recipe.

Secrets are separate inputs, not part of `config`, so docket masks them in its output.

For a key named `agent-2`:

1. Add the key to `config` in the vars file, with its own `key_env` and `token_env`.
2. Add two inputs to the recipe, both `required: true` and `sensitive: true`.
3. Add two lines under `dokku_config`, named after the key's `key_env` and `token_env`.
4. Add the two values to the vars file.

The inputs for step 2:

```yaml
    - name: proxy_key_agent_2
      required: true
      sensitive: true
      description: "Key the second agent sends as its token"
    - name: do_token_agent_2
      required: true
      sensitive: true
      description: "Real DigitalOcean token for the second agent's team"
```

The lines for step 3:

```yaml
          DIGITALOCEAN_PROXY_KEY_AGENT_2: "{{ .proxy_key_agent_2 | dq }}"
          DO_TOKEN_AGENT_2: "{{ .do_token_agent_2 | dq }}"
```

## Keep the agent away from the server

The Dokku server and the vars file both hold the real tokens. The agent must not have access to either. See [Deployment](deployment.md#keep-digitalocean-proxy-out-of-the-agents-reach).

## See also

- [Configuration](configuration.md) - what goes in the `config` input
- [Terraform](terraform.md#provider-setup) - pointing the provider at the deployed domain
- [Deployment](deployment.md) - one team per key, and the second cap to set in DigitalOcean
