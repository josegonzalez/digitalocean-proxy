# Deployment

## Keep the proxy out of the agent's reach

The proxy's environment holds the real DigitalOcean tokens. Run it somewhere the agent can't reach: the agent must not be able to read its environment, its config or its host. The agent only needs the proxy's URL and its own key.

## One team per key

Create a dedicated DigitalOcean team for each key and a token for that team. The proxy counts what the team has, so anything else in the team counts against the key's limits.

## A second cap

The proxy is one layer. Also:

- lower each dedicated team's own DigitalOcean resource limits
- add a DigitalOcean spend alert for each team

A Kubernetes cluster creates load balancers and volumes without going through the proxy, so the team limits are the only cap for those.

## Running it

```shell
export DIGITALOCEAN_PROXY_KEY_AGENT_1=<a long random value>
export DO_TOKEN_AGENT_1=<the team's DigitalOcean token>
PORT=5000 digitalocean-proxy server --config digitalocean-proxy.yml
```

Put it behind TLS. `GET /healthz` is the health check.

Pending changes and the snapshot floor are kept in memory, so run one instance per config.

To deploy to a Dokku server, see [Dokku](dokku.md).
