# Open questions

Points that could not be decided from the requirements. Each has the current
behaviour, so nothing is blocked.

## 1. Do previews need secrets from the server?

API keys or passwords cannot be passed to a preview unless they are written into
`compose.preview.yml` in the repository.

**Now:** not supported. **Option:** a server-side file of variables that selected
services may receive. This needs a decision on which branches may read them.

Answer: no

## 2. Should Branchverse also verify the Cloudflare Access token?

Branchverse trusts every request that reaches its front network.

**Now:** the deployment example listens on that network only, which keeps
previews out. A wrong Access policy or another container on that network would
still get in. **Option:** verify the token in Branchverse as a second barrier.
This needs your team domain and the application audience tag.

Answer: no

## 3. Does the allow-list fit your Compose setup?

We have not seen your application's Compose file. `build`, `env_file`, `configs`,
`secrets`, `ports`, `deploy` and host paths are rejected
([reference](docs/user/compose-file.md)).

**Wanted:** try your file and name any key you miss.

Answer: looks good for now

## 4. Which registry holds your images?

**Now:** any registry works through `docker-config/config.json`; only GHCR is
documented, and only a local registry is tested.

Answer: the image/registry should be set in the config. The tag should then be derrived from the PRs

## 5. Which domain will you use?

A first-level wildcard (`*.example.com`) works with Cloudflare's free
certificate and takes over every subdomain of that domain. A deeper wildcard
needs an extra certificate product.

**Wanted:** the domain, to confirm the Cloudflare steps, which have not been
tested against a real account.

Answer: I setup multilevel subdomains without a valid cert, but thats fine for now.

## 6. Should old images be removed automatically?

**Now:** no; [operations](docs/user/operations.md#cleaning-up) describes a manual
command. Automatic pruning could delete images of other workloads.

Answer: The server only hosts this one application, so we are save to clean up unused docker images after some time

## 7. Should previews get default resource limits?

**Now:** none; a Compose file can set `mem_limit` and `cpus`.

Answer: not for now, maybe later

## 8. Should the overview show the commit an image was built from?

**Now:** it shows the commit in the repository. If your CI sets the
`org.opencontainers.image.revision` label (the example workflow does), Branchverse
could show whether the running image is current.

Answer: if the label is present we should use it, but its not mandatory

## 9. When should the first release be published?

Until a release exists, `ghcr.io/neokil/branchverse:latest`, the default of the
deployment example, cannot be pulled.

Answer: thats fine