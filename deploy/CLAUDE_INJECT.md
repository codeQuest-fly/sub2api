# claude-inject container accounts

Sub2API can create Claude Code accounts whose OAuth / Setup Token credential is
owned by an isolated `claude-inject` container. The gateway uses the account's
internal API key and private base URL; it never reads or refreshes the Anthropic
token.

## Runtime requirements

The Sub2API container needs the Docker CLI and Compose plugin, plus a Docker API
endpoint. Do **not** mount `/var/run/docker.sock` into Sub2API directly. Run a
restricted socket proxy on a dedicated control network:

```yaml
services:
  docker-socket-proxy:
    image: tecnativa/docker-socket-proxy:latest
    environment:
      CONTAINERS: "1"
      NETWORKS: "1"
      VOLUMES: "1"
      IMAGES: "1"
      INFO: "1"
      VERSION: "1"
      POST: "1"
      DELETE: "1"
      EXEC: "0"
      BUILD: "0"
      SWARM: "0"
      SERVICES: "0"
      TASKS: "0"
      NODES: "0"
      SECRETS: "0"
      CONFIGS: "0"
    volumes:
      - /var/run/docker.sock:/var/run/docker.sock:ro
    networks:
      - docker-control

  sub2api:
    environment:
      DOCKER_HOST: tcp://docker-socket-proxy:2375
      INJECT_ENABLED: "true"
      INJECT_DATA_DIR: /opt/sub2api-deploy/data/inject
      INJECT_HOST_DATA_DIR: /opt/sub2api-deploy/data/inject
      INJECT_SUB2API_NETWORK: sub2api-deploy_sub2api-network
      INJECT_IMAGES: >-
        claude-inject-reconstructed:2.1.300-sub2api-r7-20261021=2.1.300
      INJECT_EGRESS_IMAGE: claude-inject-reconstructed:2.1.300-sub2api-r7-20261021
      INJECT_NATIVE_SO: /opt/claude-inject-account3/native/inject.so
      INJECT_NATIVE_PUBLIC_KEY: /opt/sub2api-deploy/data/inject-assets/native_public_key
      INJECT_NATIVE_LICENSE: /opt/sub2api-deploy/data/inject-assets/native_license.env
      INJECT_SLOT_TEMPLATE: /opt/claude-inject-account3/slot-template
      INJECT_IDENTITY_PASSWD: /opt/sub2api-deploy/data/inject-assets/passwd
      INJECT_IDENTITY_GROUP: /opt/sub2api-deploy/data/inject-assets/group
    volumes:
      - ./data:/app/data
      # Same path inside and on the host, because Docker resolves bind sources
      # from the generated compose file on the host.
      - ./data:/opt/sub2api-deploy/data
    networks:
      - sub2api-network
      - docker-control

networks:
  sub2api-network:
  docker-control:
    internal: true
```

`INJECT_DATA_DIR` and `INJECT_HOST_DATA_DIR` must resolve to the same path inside
the Sub2API container. The directory must be writable by the Sub2API user and
visible to the Docker daemon at that absolute path.

## Per-account stack

For each account Sub2API creates a Compose project containing:

- `init`: one-shot volume ownership fixup (runs as root, no network)
- `app`: claude-inject app, internal-only network, no host ports
- `egress`: SOCKS5-to-HTTP relay, attached to the Sub2API network with a unique
  alias

The app and state volumes are unique per account. OAuth tokens and Setup Tokens
are stored only under `/home/ci/.claude-inject` in the account state volume.
Go-side token refresh is hard-disabled for these accounts.

## Authorization modes

- **OAuth**: Sub2API asks the container for a PKCE URL, then sends only the
  authorization callback back to the container.
- **Setup Token**: the token is sent once to the container, persisted in its
  private state volume, and is never stored in the Sub2API account row. The
  container runs with `CC_OAUTH_AUTO_REFRESH=0` because setup tokens have no
  refresh token.

## Egress proxy selection and cold start

- The UI selects an active `socks5` or `socks5h` proxy from the Sub2API proxy
  pool; the proxy URL and password never leave the server.
- Each account stack is intentionally cold:
  - `CC_AUTO_SESSION=0`
  - `CC_POOL_MIN_READY=0`
  - `CC_LAZY_BOOTSTRAP=1`
  - no synthetic bootstrap prompt
- The first real request starts a worker and gets a short `503 pool_warming`.
  The first user text from that request is used once to initialize the native
  interactive worker; Sub2API then retries the same request on the same account
  with `Retry-After`, bounded by roughly 60 seconds. It does not fail over or
  mark the account temporarily unschedulable for this warm-up case.

Voice authorization is intentionally not enabled.

---

# claude-inject source and upgrade SOP (2026-11-05)

This section is the operator/agent entry point for rebuilding or upgrading
claude-inject. Read it before changing any inject account or image.

## 1. Source of truth

The claude-inject source is **not** in this Sub2API repository and is **not** in
the old build directories on `ubuntu-24`.

Current source on the operator Mac:

```text
/Users/mac/work/ai/agents/rea-ubuntu24-8081-20261014/reconstruction/claude-inject
```

Current r12 baseline:

```text
branch: main
commit: 40479a8
tag:    r12-tooljson-20261031
```

The repository has no configured git remote. The source currently lives only on
this Mac; the server stores built images and the catalog, not the full source.

These server paths are **not** the current source:

```text
/opt/claude-inject-rebuilt-20261015       # account1 old build directory
/opt/claude-inject-account3/build-context # old build context
/tmp/r12-build-20261031                   # Dockerfile + built pyz only
```

Do not rebuild from those directories. They are stale and can silently produce
an old image.

## 2. Current images and catalog

Production catalog file:

```text
/opt/sub2api-deploy/data/inject/versions.json
```

Recent versions:

| Version | Image tag | Digest | Notes |
|---|---|---|---|
| r7 | `claude-inject-reconstructed:2.1.300-sub2api-r7-20261021` | `sha256:f6f8061d3569b68e53b512f069fc279c8c50ec763830d4e310e350ec0443f9c7` | old baseline |
| r8 | `claude-inject-reconstructed:2.1.300-sub2api-r8-20261022` | `sha256:f52668ea6d79db6e200d64a37017c599c1390fabb0edb93cf82a931646136f32` | multi-session + affinity |
| r10 | `claude-inject-reconstructed:2.1.300-sub2api-r10-20261022` | `sha256:7e6f5facda171133aa6fb1d595d5c1aba3f72087e09c0b0e13b3808bc97909a1` | request-triggered growth; no prewarm |
| r11 | `claude-inject-reconstructed:2.1.300-sub2api-r11-20261026` | `sha256:854241ef1993e72e3dcc1df0be097f78fdb069bd0b73d07f9adb5af94537a863` | profile / accountUuid seed |
| r12 | `claude-inject-reconstructed:2.1.300-sub2api-r12-20261031` | `sha256:beeff6eafb35709377f115c310a4c6fd8dab26e47a020f9180f764654830581a` | tool JSON relay fallback |
| r13.1 | `claude-inject-reconstructed:2.1.300-sub2api-r13.1-20261129` | `sha256:bfc5a145dd952b216c037b7e941bb5ab17e9d9f833240900e0fe12c994bc23d2` | 128 MiB bodies; strict relayed tool JSON |
| r13.2 | `claude-inject-reconstructed:2.1.300-sub2api-r13.2-20261222` | `sha256:cd5412a6750f3b25bcd21873636fc29203249676976e35d3092d6e29aa646ed8` | worker recovery; TPM pre-execution release; runtime error termination; previous default (rollback) |
| r13.3 | `claude-inject-reconstructed:2.1.300-sub2api-r13.3-opus56-20261223` | `sha256:35215e62c653f554dd34256a88fb0954356cd80954a68010e90c16579a0b8c53` | native 2.1.300 catalog adds `claude-opus-5-6` native 1M (stops auto-compact); previous default |
| r13.4 | `claude-inject-reconstructed:2.1.300-sub2api-r13.4-outbound-limit-20261225` | `sha256:7e5c45d7573241b16f61bfea068994aca0349e5e5bad6b47bde878249144c1a5` | outbound wire sanitizer follows `CC_MAX_REQUEST_BYTES`; fixes >8 MiB requests skipping tool dedupe; **catalog default** |

Current r13.4 artifact hashes:

```text
pyz:    463f7bbcc98ccddf10fcd72508c3ddc1541f08e3caaf6ead4dd7c4297e54c1ba
native: e685444e50d9673707052916acb9866896b7c522862b7d93daf20a0026676dc6
```

r13.4 catalog entry:

```text
id: v-bd44829ff4c5b16f
label: 2.1.300-r13.4-outbound-limit
status: active
is_default: true
image_digest: sha256:7e5c45d7573241b16f61bfea068994aca0349e5e5bad6b47bde878249144c1a5
```

r13.3 rollback entry: `v-6b2b87699e910f0a` (active, `is_default=false`).
r13.2 rollback entry: `v-df605ff1f591b8b0` (active, `is_default=false`).
Catalog backup created after the update:
`/opt/sub2api-deploy/backups/versions.json.post-r13.3-20261223-024800`;
r12 catalog backup: `/opt/sub2api-deploy/data/inject/versions.json.bak-20261031-r12`.

Important: production `INJECT_IMAGES` in
`/opt/sub2api-deploy/docker-compose.local.yml` only seeds r7. The persisted
`versions.json` is the source of truth for r8/r10/r11/r12. Adding a version to
`INJECT_IMAGES` requires a Sub2API restart; prefer the admin API/UI instead.

## 3. Local build prerequisites

The server has no Bun. Build the pyz on the Mac, then copy it to the server.

Use explicit tool paths; the default `python3` on this Mac is 3.9 and cannot
import the project (`dataclass(slots=True)` fails):

```text
Bun:    /Users/mac/.bun/bin/bun
Python: /opt/homebrew/bin/python3.13
```

Run:

```bash
cd /Users/mac/work/ai/agents/rea-ubuntu24-8081-20261014/reconstruction/claude-inject

export PATH="$HOME/.bun/bin:/opt/homebrew/bin:$PATH"

~/.bun/bin/bun test tests
/opt/homebrew/bin/python3.13 -m unittest discover -s tests -p 'test_*.py' -v

# Full gate: build + Python + runtime + compile
/opt/homebrew/bin/python3.13 scripts/verify.py
```

For a build only:

```bash
/opt/homebrew/bin/python3.13 scripts/build.py
cat dist/build-manifest.json
shasum -a 256 dist/claude-inject.pyz
```

`scripts/build.py` bundles `server/runtime/entry.js` into
`py_module/runtime_payload.js` and packages `dist/claude-inject.pyz`. Never
package an older runtime payload before rebuilding the JS bundle.

## 4. Build an app-only image

Current architecture: the app image contains the native Claude binary and the
pyz. The egress image is separate and must not be changed for an app upgrade.

For r12 the base was r11:

```text
FROM claude-inject-reconstructed:2.1.300-sub2api-r11-20261026
```

General app-only build:

```bash
# from the Mac
cd /Users/mac/work/ai/agents/rea-ubuntu24-8081-20261014/reconstruction/claude-inject

ssh ubuntu-24 'rm -rf /tmp/claude-inject-build && mkdir -p /tmp/claude-inject-build'
scp dist/claude-inject.pyz ubuntu-24:/tmp/claude-inject-build/claude-inject.pyz

ssh ubuntu-24 '
  cat > /tmp/claude-inject-build/Dockerfile <<"EOF"
FROM claude-inject-reconstructed:<base-tag>
USER root
COPY claude-inject.pyz /opt/ci/claude-inject.pyz
RUN chmod 0444 /opt/ci/claude-inject.pyz
USER 10001:10001
EOF
  cd /tmp/claude-inject-build
  DOCKER_BUILDKIT=1 docker build --network none \
    -t claude-inject-reconstructed:<new-tag> .
'
```

Choose the base by the target account's identity baseline:

```text
r10 account -> build from r10 base (e.g. r10.1)
r11/r12 account -> build from r11 base (r12.1 etc.)
```

Do not move an r10 account to r12 just to get a tool JSON fix: r12 is based on
r11 and therefore adds r11's profile/accountUuid behavior. If 432 needs only the
tool fix while staying on r10, build a dedicated r10.1 image.

Verify the result:

```bash
ssh ubuntu-24 '
  docker image inspect claude-inject-reconstructed:<new-tag> \
    --format "{{index .RepoDigests 0}}"
  docker run --rm --network none --entrypoint sh \
    claude-inject-reconstructed:<new-tag> \
    -c "sha256sum /opt/ci/claude /opt/ci/claude-inject.pyz"
  docker run --rm --network none --entrypoint python3 \
    claude-inject-reconstructed:<new-tag> \
    /opt/ci/claude-inject.pyz --help
'
```

Compare the native binary hash with the base. For r10/r11/r12 it is:

```text
1b9636f0d07b9cf96e514313e691c1b11715f54de38eff4d9f17d6252edc1da1
```

If that hash changed, stop: you are changing the native/TLS surface unless that
was explicitly intended.

## 5. Register the version in the catalog

Preferred: Sub2API admin UI or API.

```http
POST /api/v1/admin/accounts/inject/versions
Content-Type: application/json

{
  "image": "claude-inject-reconstructed:2.1.300-sub2api-r12-20261031",
  "label": "2.1.300-r12",
  "cli_version": "2.1.300",
  "notes": "tool JSON relay fallback; streaming raw passthrough; non-stream strict; no gateway sentinel"
}
```

The backend resolves `image_ref` and `image_digest` from the image's
`RepoDigests`, so the image must already exist on the Docker host.

If the admin API is unavailable, the file fallback is:

```bash
ssh ubuntu-24 'cp -a /opt/sub2api-deploy/data/inject/versions.json \
  /opt/sub2api-deploy/data/inject/versions.json.bak-$(date +%Y%m%d-%H%M%S)'
```

Then add one JSON object with:

```json
{
  "id": "v-<first 16 hex of sha256(tag)>",
  "label": "2.1.300-r12",
  "tag": "claude-inject-reconstructed:2.1.300-sub2api-r12-20261031",
  "cli_version": "2.1.300",
  "status": "active",
  "is_default": false,
  "notes": "tool JSON relay fallback; streaming raw passthrough; non-stream strict",
  "image_ref": "claude-inject-reconstructed@sha256:<digest>",
  "image_digest": "sha256:<digest>",
  "created_at": <unix-seconds>,
  "updated_at": <unix-seconds>
}
```

Keep `versions.json` at mode `0600`; on this host the file is owned by `www:www`
even though the Sub2API container currently runs as root. Do not make it
world-readable.

## 6. Upgrade an account

Preferred: Sub2API admin UI -> Accounts -> inject account -> version upgrade.

API equivalent:

```http
PATCH /api/v1/admin/accounts/{account_id}/inject
Content-Type: application/json

{
  "version_id": "v-4e9e28a06ef2054c"
}
```

This recreates the app container with the selected image. It preserves the
account home/state volumes and the egress container; it does not change the
proxy, subnet, device identity, or session data.

Do not upgrade by editing the SQL `accounts` row directly. The service owns the
app/egress lifecycle and records `extra.inject.version_id`,
`version_label`, `image`, and `cli_version`.

Current policy:

```text
432 stays on r10 unless explicitly approved otherwise.
```

## 7. Rollback

Rollback one account:

```http
PATCH /api/v1/admin/accounts/{account_id}/inject
{"version_id":"<previous-version-id>"}
```

Rollback the catalog entry:

```text
restore /opt/sub2api-deploy/data/inject/versions.json.bak-20261031-r12
```

Then recreate the app container. Do not delete the account home/state volumes,
the egress container, the subnet, or the proxy binding as part of an image
rollback.

## 8. Post-upgrade verification

```bash
ssh ubuntu-24 '
  docker ps --filter name=inject-<deployment-id> \
    --format "{{.Names}} {{.Image}} {{.Status}}"
  docker exec inject-<deployment-id>-app \
    sha256sum /opt/ci/claude-inject.pyz /opt/ci/claude
'
```

```bash
# run on ubuntu-24
docker exec sub2api-postgres psql -U sub2api -d sub2api -Atc \
  "select id, extra->'inject'->>'image', extra->'inject'->>'version_id' \
   from accounts where id=<account-id>;"
```

Check:

```text
app container healthy
egress container still the same r7 image
pyz hash matches the built artifact
native hash unchanged
account extra.inject.image/version_id updated
no proxy/subnet/session/device changes
```

For request-path comparison, inspect `__ccWireStats` when an inspector session
is available: header names, billing header, tools policy, and native CLI version
must stay unchanged for the same client.

## 9. Version history and known r12 issue

```text
r7   old baseline
r8   multi-session + hard session affinity
r10  request-triggered growth; min_ready=0; no prewarm; 2s busy wait
r11  profile.json + oauthAccount/accountUuid seed; no TLS/header/tool changes
r12  tool JSON relay fallback: empty delta -> {}, non-empty malformed continues
```

r12 is the only version that changes request-loop behavior. Its current
`MessageAccumulator` fail-open is too broad:

```text
empty input_json_delta        -> {}        (safe)
non-empty malformed/truncated -> continue  (dangerous; client may retry)
missing content_block_stop    -> continue  (dangerous; client fallback/retry)
```

The recommended r12.1 behavior is:

```text
empty input_json_delta -> {}
non-empty malformed    -> 502
missing block stop     -> 502
```

This preserves the no-arg-tool fix and restores the r11 circuit breaker.

2026-11-02 incident summary:

```text
r12 accounts 443-449 were a new Apple-subscription batch.
443/444/447 were on proxy 14 (50.3.54.125); 444/447 got 401 revoked.
449 was on proxy 15 (206.40.220.163); 401 revoked after 10 minutes.
448 had proxy_id=12 but proxy_exit_ip=50.3.54.125 and a 429/502 storm.
445/446 on proxies 12/13 stayed active; 439 (older, r12) also stayed active.
```

The deaths cluster by proxy/new-account batch, not by r12 alone. r12's broad
fail-open is the only r12-specific request amplifier; do not treat r12 as a
drop-in for new accounts until r12.1 narrows it.

## 9.1 2026-12-22 r13.2 deployment (production)

```text
sub2api image:
  weishaw/sub2api:inject-20261222-r13.2
  digest sha256:05e6ca6a55f18a6ff43fa583a13e13fe251effa6869a69f69c4382208c8fdd44

claude-inject catalog entry:
  id v-df605ff1f591b8b0
  label 2.1.300-r13.2
  tag claude-inject-reconstructed:2.1.300-sub2api-r13.2-20261222
  digest sha256:cd5412a6750f3b25bcd21873636fc29203249676976e35d3092d6e29aa646ed8
  status active
  is_default true
```

- `versions.json` backup before the update:
  `/opt/sub2api-deploy/backups/versions.json.pre-r13.2-20261222-083729`
  and `/opt/sub2api-deploy/data/inject/versions.json.bak-20261222-r13.2`.
- sub2api compose backup and database dump:
  `/opt/sub2api-deploy/backups/*pre-r13.2-20261222-083729*`.
- Only sub2api was recreated. Existing Claude-inject account containers and
  their image bindings were left unchanged; account 432 remains on r10.
- New accounts created through the admin UI now select r13.2 by default.
- Rollback sub2api: restore `docker-compose.local.yml` backup, then recreate
  `sub2api`. Rollback catalog: restore `versions.json` backup. Do not delete
  account volumes, egress containers, or proxy bindings.

## 9.2 2026-12-23 sub2api per-turn output_config fix

```text
sub2api image:
  weishaw/sub2api:inject-20261223-r13.2-per-turn
  digest sha256:e668a3e9e3ce8085a837ed8f88483ae5440e7613f07c57c6db4f1538300b8fed
```

- Adds `BetaMidConversationOutputConfig` and `BetaPerTurnControl` compatibility
  to `sanitizeAnthropicBodyForBetaTokens`: message-level `output_config` is
  preserved when either beta is present in the outgoing `anthropic-beta`, and
  stripped (with empty system control messages removed) otherwise. This
  applies to claude-inject accounts through the API-key branch of
  `buildUpstreamRequest`; inject accounts remain API-key transport with OAuth
  owned by the container.
- Previous sub2api image for rollback:
  `weishaw/sub2api:inject-20261222-r13.2`
  (`sha256:05e6ca6a55f18a6ff43fa583a13e13fe251effa6869a69f69c4382208c8fdd44`).
- No catalog change: r13.2 remains the default claude-inject version.

## 9.3 2026-12-23 claude-inject message-level output_config hotfix

```text
sub2api image:
  weishaw/sub2api:inject-20261223-r13.2-inject-fix
  digest sha256:39666b42764c7123e1d07f8ed2bfbfd69d4df3387f4404f364e40fcf0a4e948b
```

- Older claude-inject containers (native CLI 2.1.300) do not recognize newer
  models such as `claude-opus-5-6` for per-turn effort, so forwarding
  message-level `output_config` lets the container emit the field without the
  matching beta and Anthropic returns `messages.N.output_config: Extra inputs
  are not permitted`.
- For `IsClaudeInject()` accounts, sub2api now strips message-level
  `output_config` before forwarding to the container (empty system control
  messages are removed entirely; top-level `output_config.effort` is kept).
  This is a sub2api-side hotfix; the container native runtime remains
  responsible for its final OAuth request.
- Previous sub2api image for rollback:
  `weishaw/sub2api:inject-20261223-r13.2-per-turn`
  (`sha256:e668a3e9e3ce8085a837ed8f88483ae5440e7613f07c57c6db4f1538300b8fed`).
- No catalog change: r13.2 remains the default claude-inject version.

## 9.4 2026-12-23 failed request body dump

```text
sub2api image:
  weishaw/sub2api:inject-20261223-r13.2-error-dump
  digest sha256:d796ae6d631007fbfa2b73b93f2b04735951072ef8a7415698f3c63d3b8e4c79
```

- Failed gateway requests now write complete bodies under
  `/app/data/error-requests/<request_id>/` (host
  `/opt/sub2api-deploy/data/error-requests/<request_id>/`):
  `client.body`, `upstream.body`, and `meta.json` (request/account/model/
  upstream status/error/beta fields). Files are mode `0600`, directories `0700`,
  and older than 7 days are pruned best-effort. Override the directory with
  `SUB2API_ERROR_REQUEST_DUMP_DIR`; it is enabled automatically when
  `/app/data` exists.
- Previous sub2api image for rollback:
  `weishaw/sub2api:inject-20261223-r13.2-inject-fix`
  (`sha256:39666b42764c7123e1d07f8ed2bfbfd69d4df3387f4404f364e40fcf0a4e948b`).
- No catalog change: r13.2 remains the default claude-inject version.

## 9.5 2026-12-23 claude-inject system message fold

```text
sub2api image:
  weishaw/sub2api:inject-20261223-r13.2-system-fold
  digest sha256:17c2a5fb26672365ef8f52c67ea1c42752895ce5f3b1e09396900118af5e4a06
```

- For `IsClaudeInject()` accounts, in addition to stripping message-level
  `output_config`, `sanitizeClaudeInjectRequestBody` now removes content-bearing
  `role:"system"` messages from `messages` before forwarding to the container:
  leading system messages are appended to the top-level `system` prompt, and
  mid-conversation text system messages are appended to the preceding `user`
  message as text blocks (the documented no-beta fallback). Empty system control
  messages are dropped; non-text system blocks are left untouched. Applied on
  `buildUpstreamRequest`, API-key passthrough, and both count_tokens paths.
- Root cause: Claude Code 2.1.352/2.1.356 inserts mid-conversation
  `role:"system"` turns (model-switch and slow-command reminders); the inject
  container native CLI 2.1.300 does not enable mid-conversation-system for
  `claude-opus-5-6`, so the upstream returns 400 at that message.
- Previous sub2api image for rollback:
  `weishaw/sub2api:inject-20261223-r13.2-error-dump`
  (`sha256:d796ae6d631007fbfa2b73b93f2b04735951072ef8a7415698f3c63d3b8e4c79`).
- No catalog change: r13.2 remains the default claude-inject version.

## 9.6 2026-12-23 claude-inject r13.3 — claude-opus-5-6 native 1M catalog

```text
claude-inject image:
  claude-inject-reconstructed:2.1.300-sub2api-r13.3-opus56-20261223
  digest sha256:35215e62c653f554dd34256a88fb0954356cd80954a68010e90c16579a0b8c53
pyz:    84b3a26e4ab6d892b69f004d842d082146ca8ecfbde79eb55d5b25e2ee5ecfc2
native: e685444e50d9673707052916acb9866896b7c522862b7d93daf20a0026676dc6

catalog entry:
  id v-6b2b87699e910f0a
  label 2.1.300-r13.3-opus56
  status active
  is_default true
```

- Root cause of the 33–75 s first byte on large `claude-opus-5-6` requests:
  native CLI 2.1.300 did not contain `claude-opus-5-6` in its baked model
  catalog, fell back to a 200k context window, and triggered internal
  auto-compact at ~180k before sending the main request.
- The patched 2.1.300 carrier adds `claude-opus-5-6` to
  `/$bunfs/root/chunk-g2bbyzcc.js` (catalog entry with
  `context.window=1e6` and `context.native_1m=true`, plus `CATALOG_ID_TO_KEY`)
  and to `/$bunfs/root/chunk-rnns9vyr.js` (`CATALOG_MODEL_IDS`). The binary is
  otherwise based on the r13.2 runtime.
- Isolated candidate validation: one `claude-opus-5-6` request with ~464k input
  tokens returned HTTP 200 in 2.38 s (first byte 2.36 s), with exactly one
  upstream `/v1/messages` request and no compaction request.
- Production rollout: catalog default switched to r13.3; accounts 468 and 471
  upgraded and healthy; account 432 unchanged on r12 (`v-4e9e28a06ef2054c`).
- Cutover note: two in-flight requests on account 468 were interrupted when its
  app container was recreated (`stream usage incomplete: missing terminal
  event`); subsequent requests completed with HTTP 200.
- Rollback: `PATCH /api/v1/admin/accounts/inject/versions/v-6b2b87699e910f0a`
  with `{"is_default":false}` and set `v-df605ff1f591b8b0` default; rollback
  accounts 468/471 to `v-705139e8036cda83` (r13.1, digest
  `sha256:bfc5a145dd952b216c037b7e941bb5ab17e9d9f833240900e0fe12c994bc23d2`)
  or `v-df605ff1f591b8b0` (r13.2). Do not delete account volumes, egress
  containers, or proxy bindings.

## 9.7 2026-12-25 claude-inject r13.4 — outbound sanitizer limit

```text
claude-inject image:
  claude-inject-reconstructed:2.1.300-sub2api-r13.4-outbound-limit-20261225
  digest sha256:7e5c45d7573241b16f61bfea068994aca0349e5e5bad6b47bde878249144c1a5
pyz:    463f7bbcc98ccddf10fcd72508c3ddc1541f08e3caaf6ead4dd7c4297e54c1ba
native: e685444e50d9673707052916acb9866896b7c522862b7d93daf20a0026676dc6

catalog entry:
  id v-bd44829ff4c5b16f
  label 2.1.300-r13.4-outbound-limit
  status active
  is_default true
```

- Root cause: r13.1 raised the inbound request-body bound to 128 MiB, but
  `server/runtime/upstream.js` still had hardcoded 8 MiB guards in
  `readBodyText()` and `sanitizeWireBody()`. Requests above 8 MiB skipped
  outbound sanitization, so native CLI merged-tool duplicates reached
  Anthropic as `400 tools: Tool names must be unique.`; billing-header
  sanitization and cache_control normalization were skipped too.
- Change: outbound body reads and `sanitizeWireBody()` now reuse
  `maxRequestBytes()` / `CC_MAX_REQUEST_BYTES` (default 128 MiB), with
  UTF-8 byte checks for string bodies and the same limit for Uint8Array
  bodies. `dedupeToolDefinitions()` accepts the same limit for tests.
- Validation: Python 264 tests, Bun 102 tests, compile pass; added >8 MiB
  string/Uint8Array, env-limit, and `lastRequest`/dedupe stats regression
  tests. Accounts 468/471 upgraded and healthy; account 432 unchanged.
- Rollback: set default back to `v-6b2b87699e910f0a` (r13.3) and rollback
  accounts 468/471 to that version; previous image digest
  `sha256:35215e62c653f554dd34256a88fb0954356cd80954a68010e90c16579a0b8c53`.
  Do not delete account volumes, egress containers, or proxy bindings.

## 9.8 2026-12-26 remove inject exit-IP uniqueness fence

```text
sub2api image:
  weishaw/sub2api:inject-20261226-no-exit-ip-fence
  digest sha256:e19e615d7825ac9234fa5edb8740c0c2184c826c7274a489edb67b281baa695b
```

- Removed the `INJECT_EXIT_IP_IN_USE` check from both
  `POST /api/v1/admin/accounts/inject` and
  `PATCH /api/v1/admin/accounts/{id}/inject/egress`.
  Reusing the same proxy/exit IP for multiple Claude inject accounts is
  allowed again, matching the previous behavior.
- The per-stack proxy probe and metadata refresh (`proxy_exit_ip` etc.) are
  unchanged; only the cross-account uniqueness rejection was removed.
- Previous sub2api image for rollback:
  `weishaw/sub2api:inject-20261223-r13.2-system-fold`
  (`sha256:17c2a5fb26672365ef8f52c67ea1c42752895ce5f3b1e09396900118af5e4a06`).
- Compose backup:
  `/opt/sub2api-deploy/backups/docker-compose.local.yml.pre-no-exit-ip-fence-20261226-075218`;
  container inspect backup:
  `/opt/sub2api-deploy/backups/sub2api-container-pre-no-exit-ip-fence-20261226-075218.json`.

## 10. Hard rules

```text
Never change the native binary for an app-only tool fix.
Never change the egress image for an app-only upgrade.
Never change TLS/headers/tools/system prompt/session/device to fix a tool JSON issue.
Never build from /opt/claude-inject-rebuilt-20261015 or an old build-context.
Never assume the server has Bun; build the pyz on the Mac.
Never use the default python3 on the Mac; use /opt/homebrew/bin/python3.13.
Never replace 432 or another account without explicit approval.
Never print secret files, OAuth tokens, proxy passwords, or management tokens.
```

Sub2API's docker-socket proxy sets `BUILD=0`; Sub2API cannot build images.
Build on the Docker host (`ubuntu-24`) with SSH, then register the local image.

When publishing a new version (r12.1 / r13 ...), update this document's version
table, current tag/commit, catalog id, digest, and known-issue section in the
same change. Do not leave the SOP pointing at an older tag.

