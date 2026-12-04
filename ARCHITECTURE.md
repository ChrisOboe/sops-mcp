# Architecture

See the [README](README.md) for installation, MCP client configuration, tool
examples, and operating limits.

## Server and file handling

[main.go](main.go) validates the configured age identity path, resolves the SOPS
executable, and registers `generate_secret` and `list_secrets` with the Go
MCP SDK over stdio. Generation requests carry a file and key path. The
response echoes those fields. Neither tool accepts or returns secret values.

[store.go](store.go) resolves the caller's file path and opens its parent as an
`os.Root` so file operations use the same directory handle. Each request
targets a single regular YAML or JSON file. The process's operating system
permissions determine which directories it can open.

## Write lifecycle

1. Validate the file format and key path. For an existing file, inspect its SOPS
   envelope and reject any existing target key.
2. Generate 32 bytes with Go's `crypto/rand` and encode them as unpadded
   base64url. For a new file, marshal the requested mapping and send it over stdin to
   `sops encrypt`. Run SOPS from the destination directory and provide the
   destination file name so SOPS can select the applicable creation rule.
3. For an existing file, copy its contents to a private temporary directory and
   run `sops set --value-stdin` on that copy. SOPS uses the existing recipients,
   decrypts internally, and checks the file MAC. The server sends only the new
   value over stdin and keeps SOPS stderr out of tool errors.
4. Parse the result and verify that the target contains an encrypted string.
   Stage the result in the destination directory. Publish new files with a hard
   link that fails if the target already exists. Before replacing an existing
   file by rename, compare the current contents to the original snapshot.

A process-wide mutex serializes writes. The snapshot check detects external
changes made before the comparison. A separate process can still modify the
file between that comparison and the rename.

## Listing

`list_secrets` parses the SOPS envelope as a YAML node tree, which also accepts
JSON mappings. It checks for SOPS metadata and traverses nested mappings,
returning paths to scalar values with a SOPS encryption marker. It skips the
metadata mapping and sequence contents. This path does not invoke SOPS or use
the age identity. The envelope check is structural and does not verify the MAC.

## Build and development

[flake.nix](flake.nix) defines the Go package, development shell, and checks.
The package version uses the date from the native flake source metadata
(`lastModifiedDate`) and the revision from `dirtyShortRev` or `shortRev`.
The dirty revision already includes its suffix. Sources without those fields
fall back to the date `1970.01.01` or the revision `unknown`, as applicable.
The build uses vendored Go dependencies and wraps the binary with SOPS on its
runtime path.

```sh
nix develop
go test ./...
golangci-lint run
nix flake check
```

[store_test.go](store_test.go) checks the file format rules and runs an MCP
integration test with SOPS, `age-keygen`, and an ephemeral identity. The test
verifies the two-tool interface, generation and duplicate rejection, encrypted
storage, absolute and relative file paths, and listing without the identity. It
also checks that generated plaintext is absent from tool responses. The Flake's package
check provides both executables.

[.golangci.yml](.golangci.yml) supplies the same lint rules for local runs and
the Flake lint check. It includes the standard checks, security scanning with
`gosec`, error handling checks with `errorlint` and `nilerr`, context checks
with `noctx`, and code quality checks with `gocritic`, `revive`, `unconvert`,
and `misspell`. Security exceptions are scoped to individual lines and
documented in the source.

Refresh the committed dependencies in `vendor/` after changing `go.mod`:

```sh
GOFLAGS= go mod tidy
GOFLAGS= go mod vendor
```
