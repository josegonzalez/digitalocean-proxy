# Deployment

This page covers where to run digitalocean-proxy, how to set up the DigitalOcean side, and what else to cap.

## Keep digitalocean-proxy out of the agent's reach

Run digitalocean-proxy somewhere the agent can't reach, other than over HTTP.

Its environment holds the real DigitalOcean tokens. An agent that can read that environment, the host or the config has the real tokens, and the limits no longer apply to it. The agent only needs two things: the URL of digitalocean-proxy and its own key.

Give the agent these and nothing else:

```shell
export DIGITALOCEAN_API_URL=https://digitalocean-proxy.example.com
export DIGITALOCEAN_TOKEN="$DIGITALOCEAN_PROXY_KEY_AGENT_1"
```

- Do not run digitalocean-proxy on the machine the agent works on.
- Do not give the agent SSH access to the host, or access to wherever the secrets are stored.

## One team per key

Create a dedicated DigitalOcean team for each key, and a token for that team.

digitalocean-proxy counts what a key has by asking DigitalOcean what exists in the team. Anything else in the team counts against the key's limits, and two keys sharing a team would each count the other's resources. Startup fails when two keys use the same token.

```yaml
keys:
  - name: agent-1
    key_env: DIGITALOCEAN_PROXY_KEY_AGENT_1
    token_env: DO_TOKEN_AGENT_1
    firewalls: {max: 2}
  - name: agent-2
    key_env: DIGITALOCEAN_PROXY_KEY_AGENT_2
    token_env: DO_TOKEN_AGENT_2
    firewalls: {max: 1}
```

Give each token only the scopes its key's policy needs. `digitalocean-proxy scopes` prints that list for each key. See [Token scopes](configuration.md#token-scopes).

```shell
digitalocean-proxy scopes --config digitalocean-proxy.yml
```

## Add a second cap

digitalocean-proxy is one layer. Also set limits in DigitalOcean itself, for each dedicated team:

- lower the team's own DigitalOcean resource limits
- add a DigitalOcean spend alert

Some costs never pass through digitalocean-proxy. A Kubernetes cluster creates load balancers and volumes on its own, and the budget is an estimate that leaves several products out. The team limits are the only cap for those. See [Budget](configuration.md#budget).

## Running it

digitalocean-proxy is one binary that reads a config and listens on one port.

```shell
export DIGITALOCEAN_PROXY_KEY_AGENT_1="$(openssl rand -hex 32)"
export DO_TOKEN_AGENT_1="your-team-digitalocean-token"
PORT=5000 digitalocean-proxy server --config digitalocean-proxy.yml
```

Check that it is up:

```shell
curl http://localhost:5000/healthz
```

Example output:

```json
{"status":"ok"}
```

- `PORT` defaults to 5000.
- `GET /healthz` needs no key. Use it as the health check.
- Put digitalocean-proxy behind TLS. The agent's key is sent in a header on every request.
- Run one instance per config. Pending changes and the snapshot floor are kept in memory, so two instances would each miss the changes the other forwarded.
- Start a new policy in [audit mode](configuration.md#audit-mode), then turn enforcement on once a full Terraform run logs no `would_reject` lines.

## See also

- [Dokku](dokku.md) - deploying to a Dokku server with docket
- [Configuration](configuration.md) - the config fields and limits
- [Terraform](terraform.md) - pointing the provider at a running digitalocean-proxy
