# Decisions

| Decision | Reason | Consequence |
| --- | --- | --- |
| Poll GitHub instead of webhooks. | The server is not reachable from GitHub. | Changes arrive after up to one interval, unless CI requests a refresh. |
| CI builds images; Branchverse pulls them. | No pull request code runs during a build on the host. | CI must follow the tag convention. |
| The application image is a setting; the tag comes from the branch. | One place names the registry. | At least one service must use `${BRANCHVERSE_APP_IMAGE}`. |
| Detect new images by pulling every interval. | Works with any registry and needs no registry API. | Registries that count checks may need a longer interval. |
| The revision label is optional. | Not every CI sets it. | Without it, the overview cannot tell whether an image is current. |
| Delete unused images built more than a day ago. | The host serves Branchverse only, and a deleted image can be pulled again. | The age counts from the build; other unused images are deleted too. |
| Requests reach previews with all their cookies and headers. | Simplicity; whoever can open a preview is trusted. | Preview code can read what the access control sends, including a session for the whole domain. |
| A host name per preview instead of `/branch` paths or a cookie. | Applications need no base path support, and previews keep separate origins. | Needs wildcard DNS and a wildcard certificate. |
| Preview hosts are `<name>.<domain>` or `<name>-<domain>`. | Free certificates often cover only one level below a domain. | With `-`, access control and DNS cover sibling names of the domain, and names are shorter. |
| One Compose project per preview, file read from the branch. | A branch can change its services. | The file is untrusted and passes an allow-list. |
| Re-serialise the validated model as JSON. | What is checked is exactly what runs. | Only Branchverse and shared variables can be interpolated. |
| One file of shared variables on the server, used by the Compose files as `${NAME}`. | Previews need secrets that must not be in the repository. | Whoever can push a previewed branch can read all of them. |
| A service receives a shared variable only where its file passes it on. | Third-party images get nothing unasked. | Each branch has to name the variables it needs. |
| The shared variables are read at the start. | Like all configuration. | Changing them needs a restart. |
| Shared values of four characters or more are hidden in messages. | Messages quote Compose files and Docker output; hiding shorter values would garble them. | Short values and container logs are shown as they are. |
| No default resource limits for now. | Not needed yet. | One preview can exhaust the host. |
| Unknown hosts get an empty 404 instead of a page or a closed connection. | Reveals nothing; a closed connection would make a proxy show its own error page. | A closed preview shows no explanation. |
| Own proxy for the preview hosts. | Routing follows the preview state without a second component. | Branchverse must run in Docker to reach previews. |
| The proxy in front, TLS and access control are left to the operator. | They depend on the infrastructure. | The deployment example only publishes a loopback port. |
| No authentication in Branchverse, and no verification of tokens of the access proxy. | Access control exists in front of it. | Exception to "enforce authorization in the backend". |
| Refuse connections on unknown addresses instead of configuring a listen address. | Safe with any configuration. | Networks joined after the start need a restart. |
| One API key for refresh requests. | The only machine access, with one caller: CI. | Whoever has it can refresh every preview. |
| One edge network per preview. | Isolates previews from each other. | Uses more Docker networks. |
| One configuration file; the only command runs the server. | Simple to operate. | No health check, backup or version command. The image has no container health check, although the standard expects health to be verified: the container tests use `/healthz`. A backup copies the stopped data directory. |
| Docker CLI and Compose binaries in the scratch image. | Exact Compose behaviour without embedding it as a library. | A larger image; the bundled binaries need updates. |
| Mount the Docker socket. | Required to manage containers. | Root-equivalent; exception to the hardening baseline. |
| No read or write timeout on the server. | Previews may stream, upload or use websockets. | Header and idle timeouts, and per-request limits on the API. |
| SQLite (pure Go driver). | One process, little data, static binary. | One instance only. |
| Standard library GitHub client. | Few endpoints do not justify a dependency. | Pagination and limits are handled here. |
| One queue for all deployments, in which only the newest state of a preview waits. | Syncs, refreshes and user actions need no coordination, and a slow preview delays no other. | With eight slow deployments at once, the others wait. |
| Actions are stored on the preview before a task carries them out. | A sync cannot drop them, and an interrupted one is resumed. | An action takes effect after the running task of that preview. |
| Delete replaces the data reset; the next sync creates the preview again. | One way to start from scratch. | The preview is gone for up to one interval. |
| A pull request preview that waits for a user is simply a stopped one. | No further state, status or button. | The overview does not tell it apart from one that someone stopped. |
| A stopped preview ignores new commits and images. | Stopping is a deliberate choice. | It stays stopped until started, deleted, or its branch needs no preview. |
| Start and restart pull only the images that depend on the preview. | The same images as every sync; others stay as they are. | A new version of, say, a database image arrives only after deleting the preview and the image cleanup. |
| TypeScript 7 checks the types; its compatibility package for TypeScript 6 serves the tools. | The type generator and linter need the old compiler API. | Two compilers are installed. |
| Override the peer versions of the type generator and the accessibility lint plugin. | They work with TypeScript 6 and ESLint 10 but do not declare it. | Remove the overrides in `web/package.json` once they do. |
