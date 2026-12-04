# sops-mcp

A local Model Context Protocol (MCP) server for writing, generating, and listing secrets in explicitly selected SOPS files. It communicates over stdio and exposes no secret-reading tool.

See [Architecture](ARCHITECTURE.md) for internals and contributor instructions.

## Install

Build with Nix flakes:

```sh
nix build
./result/bin/sops-mcp
```

To inspect the Nix package version, run `nix eval --raw .#default.version`.
Versions use `yyyy.mm.dd-shortcommitid` with a `-dirty` suffix for uncommitted
changes. A source without a Git revision uses `unknown` as the revision.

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

Updates keep the existing file's recipients. The server needs access to a key that can decrypt the file.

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

Return paths to encrypted values in nested mappings without decrypting them. Plaintext fields, sequence contents, and SOPS metadata are omitted.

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

- Connect only trusted MCP clients and use trusted SOPS configurations. A caller can target any supported file within the server process's operating system permissions. Use a restricted account or an isolated environment if you need to limit that access.
- The MCP client can see and may log values sent to `write_secret`. Use `generate_secret` when the client does not need the value. Both write tools return only the target.
- A write fails if the SOPS rules leave the target key unencrypted. Check your `.sops.yaml` creation rules or the existing file's encryption settings.
- File names and key paths are visible. A list result does not authenticate the file. Use SOPS directly when you need to verify integrity or decrypt a value.
- Avoid running multiple writers against the same checkout. An external edit can race with the server's final replacement.
