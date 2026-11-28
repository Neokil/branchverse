# Decisions

| Decision | Reason | Consequence |
| --- | --- | --- |
| Poll GitHub instead of webhooks. | The server is not reachable from GitHub. | Changes arrive after up to one interval. |
| CI builds images; Branchverse pulls them. | No pull request code runs during a build on the host. | CI must follow the tag convention. |
| Detect new images by pulling every interval. | Works with any registry and needs no registry API. | Registries with strict rate limits may need a longer interval. |
| Subdomains instead of `/branch` paths. | Applications need no base path support. | Needs a wildcard hostname and certificate. |
| One Compose project per preview, file read from the branch. | A branch can change its services. | The file is untrusted and passes an allow-list. |
| Re-serialise the validated model as JSON. | What is checked is exactly what runs. | Only Branchverse variables can be interpolated. |
| Own reverse proxy. | Routing follows the preview state without a second component. | Branchverse must run in Docker to reach previews. |
| One edge network per preview. | Isolates previews from each other. | Uses more Docker networks. |
| Docker CLI and Compose binaries in the scratch image. | Exact Compose behaviour without embedding it as a library. | A larger image; the bundled binaries need updates. |
| Mount the Docker socket. | Required to manage containers. | Root-equivalent; exception to the hardening baseline. |
| No authentication in Branchverse. | Cloudflare Access already protects the domain. | Exception to "enforce authorization in the backend". |
| No read or write timeout on the server. | Previews may stream, upload or use websockets. | Header and idle timeouts, and per-request limits on the API. |
| SQLite (pure Go driver). | One process, little data, static binary. | One instance only. |
| Standard library GitHub client. | Five endpoints do not justify a dependency. | Pagination and limits are handled here. |
| Deploy in rounds that wait for all previews. | No concurrent operations on a stack. | A slow deployment delays the next check. |
| TypeScript 5.9 and ESLint 9, not the newest majors. | The type generator and lint plugins do not support them yet. | Revisit when they do. |
