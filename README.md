# sops-mcp

A local Model Context Protocol (MCP) server for writing, generating, and listing secrets in explicitly selected SOPS files. It communicates over stdio and exposes no secret-reading tool.

## Install

Build with Nix flakes:

```sh
nix build
./result/bin/sops-mcp
```

The Nix package version uses the flake source date and short Git revision
(`yyyy.mm.dd-shortcommitid`). Nix adds `-dirty` when it detects uncommitted
changes in the Git source. Sources without Git revision metadata use
`unknown` in place of the revision. To inspect the version, run
`nix eval --raw .#default.version`.

The Nix package includes SOPS on the server's runtime path. To build without Nix, use Go 1.25 or newer and install SOPS 3.12.1 or newer on your PATH:

```sh
go build -mod=vendor -o sops-mcp .
```

## Configure

Set this variable in the MCP client's server configuration:

| Variable | Purpose |
| --- | --- |
| `SOPS_AGE_KEY_FILE` | Absolute path to an age identity file used by SOPS for updates. Keep the identity outside version control. |

Example configuration for clients that support `mcpServers`:

```json
{
  "mcpServers": {
    "sops": {
      "command": "/absolute/path/to/sops-mcp/result/bin/sops-mcp",
      "env": {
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

Every call requires a `file`, including for listing. Use an absolute path or a path relative to the MCP server process's working directory. Absolute paths are useful when the client launches the server from an unexpected directory or works with multiple repositories. The server operates on the specified file without scanning directories. Supported formats are YAML (`.yaml`, `.yml`) and JSON (`.json`) with a top-level mapping. Targets must be regular files. SOPS metadata is reserved.

### `write_secret`

Encrypt a supplied nonempty string and store it at a nested key path. Set `overwrite` to `true` to replace an existing encrypted string. Mapping keys in write paths may use letters, digits, underscores, dots, and hyphens, and must start with a letter, digit, or underscore.

```json
{
  "file": "/home/alex/projects/billing/deploy/secrets.yaml",
  "key": ["payments", "api_token"],
  "value": "example-input"
}
```

### `generate_secret`

Generate a string from 32 bytes of cryptographic randomness, encoded as unpadded base64url. Store it at a new key. The response includes the target file and key path, without the generated value.

```json
{
  "file": "/home/alex/projects/billing/deploy/secrets.yaml",
  "key": ["payments", "webhook_secret"]
}
```

### `list_secrets`

Return paths to encrypted values in nested mappings. The server inspects the encrypted document and makes no decryption call. Plaintext fields, sequence contents, and SOPS metadata are omitted.

```json
{
  "file": "/home/alex/projects/billing/deploy/secrets.yaml"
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

- Treat the MCP client, SOPS configuration, and age identity as trusted. The operating system permissions of the server process determine which files a caller can target. Run under a restricted account or in an isolated environment if you need to limit filesystem access.
- The MCP client receives whatever you send to `write_secret` and may retain it. Use `generate_secret` when the caller does not need to know the value. Both write tools return only the target.
- SOPS receives new values over stdin. On updates, SOPS decrypts existing values internally and checks the file MAC. Temporary files managed by the server contain existing file data or encrypted output. Errors do not relay SOPS stderr.
- The server verifies that SOPS encrypted the target value before publishing a new version. If a SOPS rule excludes the new key from encryption, the call fails.
- File and mapping names are visible. Listing inspects the SOPS envelope without verifying the MAC. Use SOPS directly when authenticity verification or decryption is required.
- The server serializes writes within one process and atomically publishes the result. Avoid running multiple writers against the same checkout. A concurrent external edit can race with the final replacement.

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
