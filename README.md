# sops-mcp

A local Model Context Protocol (MCP) server for writing, generating, and listing secrets in explicitly selected SOPS files. It communicates over stdio and exposes no secret-reading tool.

## Install

Build with Nix flakes:

```sh
nix build
./result/bin/sops-mcp
```

The Nix package includes SOPS on the server's runtime path. To build without Nix, use Go 1.25 or newer and install SOPS 3.12.1 or newer on your PATH:

```sh
go build -mod=vendor -o sops-mcp .
```

## Configure

Set these variables in the MCP client's server configuration:

| Variable | Purpose |
| --- | --- |
| `SOPS_MCP_ROOT` | Filesystem directory containing the allowed target files. Use the repository checkout for a single project, or a trusted parent directory for multiple repositories. |
| `SOPS_AGE_KEY_FILE` | Absolute path to an age identity file used by SOPS for updates. Keep the identity outside version control. |

Example configuration for clients that support `mcpServers`:

```json
{
  "mcpServers": {
    "sops": {
      "command": "/absolute/path/to/sops-mcp/result/bin/sops-mcp",
      "env": {
        "SOPS_MCP_ROOT": "/home/alex/projects",
        "SOPS_AGE_KEY_FILE": "/home/alex/.config/sops/age/keys.txt"
      }
    }
  }
}
```

The parent directory of each target must already exist. For new files, SOPS selects a matching creation rule from the applicable `.sops.yaml`. For example, put this file in the project root and replace the placeholder with the public recipient for your age identity:

```yaml
creation_rules:
  - path_regex: ^(deploy/.*[.]ya?ml|secrets[.]json)$
    age: age1replace_with_your_public_recipient
```

An existing file keeps its SOPS metadata and recipients. If SOPS has multiple configured decryption methods, it applies its normal decryption behavior.

## Tools

Every call requires a `file` relative to `SOPS_MCP_ROOT`, including for listing. The server operates on that file. It does not discover files or scan repositories. Supported formats are YAML (`.yaml`, `.yml`) and JSON (`.json`) with a top-level mapping. SOPS metadata is reserved.

### `write_secret`

Encrypt a supplied nonempty string and store it at a nested key path. Set `overwrite` to `true` to replace an existing encrypted string. Mapping keys in write paths may use letters, digits, underscores, dots, and hyphens, and must start with a letter, digit, or underscore.

```json
{
  "file": "billing/deploy/secrets.yaml",
  "key": ["payments", "api_token"],
  "value": "example-input"
}
```

### `generate_secret`

Generate a string from 32 bytes of cryptographic randomness, encoded as unpadded base64url. Store it at a new key. The response includes the target file and key path, without the generated value.

```json
{
  "file": "billing/deploy/secrets.yaml",
  "key": ["payments", "webhook_secret"]
}
```

### `list_secrets`

Return paths to encrypted values in nested mappings. The server inspects the encrypted document and makes no decryption call. Plaintext fields, sequence contents, and SOPS metadata are omitted.

```json
{
  "file": "billing/deploy/secrets.yaml"
}
```

Example structured result:

```json
{
  "keys": [
    ["payments", "api_token"],
    ["payments", "webhook_secret"]
  ]
}
```

## Security and operating limits

- Treat the MCP client, root directory, SOPS configuration, and age identity as trusted. A caller with access to this server can list names and request writes anywhere inside the configured root. Configure a separate root per trust boundary.
- The MCP client receives whatever you send to `write_secret` and may retain it. Use `generate_secret` when the caller does not need to know the value. Both write tools return only the target.
- SOPS receives new values over stdin. On updates, SOPS decrypts existing values internally and checks the file MAC. Temporary files managed by the server contain existing file data or encrypted output. Errors do not relay SOPS stderr.
- The server verifies that SOPS encrypted the target value before publishing a new version. If a SOPS rule excludes the new key from encryption, the call fails.
- File and mapping names are visible. Listing inspects the SOPS envelope without verifying the MAC. Use SOPS directly when authenticity verification or decryption is required.
- The server serializes writes within one process and atomically publishes the result. Avoid running multiple writers against the same checkout. A concurrent external edit can race with the final replacement.
- File paths are confined to the configured root. Keep the root and its parent directories under your control. This is a local server for trusted worktrees, not a sandbox for hostile filesystems.

## Development

```sh
nix develop
go test ./...
golangci-lint run
nix flake check
```

The lint configuration keeps golangci-lint's standard checks and adds
`gosec` for security, `errorlint` and `nilerr` for error handling, `noctx`
for request lifetimes, and `gocritic`, `revive`, `unconvert`, and `misspell`
for Go conventions and readability. Both `golangci-lint run` and the Nix
lint check use `.golangci.yml`. Security exceptions are limited to specific
lines and document why the flagged inputs are safe.

The integration test requires SOPS and `age-keygen`. Both are available in the Nix development environment and package checks. The test uses an ephemeral identity and checks MCP tool calls, update behavior, generated values, encrypted storage, and list results without the identity.

Go dependencies are committed in `vendor/`. After updating `go.mod`, refresh the module and vendor metadata:

```sh
GOFLAGS= go mod tidy
GOFLAGS= go mod vendor
```
