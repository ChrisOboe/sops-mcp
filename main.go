// Command sops-mcp serves file-scoped SOPS tools over MCP.
package main

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"log"
	"os"
	"os/exec"
	"path/filepath"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type fileInput struct {
	File string `json:"file" jsonschema:"Absolute path to the SOPS YAML or JSON file, or a path relative to the server working directory"`
}

type targetInput struct {
	fileInput
	Key []string `json:"key" jsonschema:"Ordered path of mapping keys identifying the secret"`
}

type writeInput struct {
	targetInput
	Value     string `json:"value" jsonschema:"Secret value to encrypt"`
	Overwrite bool   `json:"overwrite,omitempty" jsonschema:"Allow replacing an existing string secret"`
}

type listOutput struct {
	Keys [][]string `json:"keys"`
}

func newServer(store *secretStore) *mcp.Server {
	server := mcp.NewServer(&mcp.Implementation{Name: "sops-mcp", Version: "0.1.0"}, nil)
	mcp.AddTool(server, &mcp.Tool{Name: "write_secret", Description: "Encrypt and store a supplied string in one SOPS file."},
		func(ctx context.Context, _ *mcp.CallToolRequest, input writeInput) (*mcp.CallToolResult, targetInput, error) {
			return nil, input.targetInput, store.write(ctx, input.targetInput, input.Value, input.Overwrite)
		})
	mcp.AddTool(server, &mcp.Tool{Name: "generate_secret", Description: "Generate and encrypt a random secret without returning its value."},
		func(ctx context.Context, _ *mcp.CallToolRequest, input targetInput) (*mcp.CallToolResult, targetInput, error) {
			var entropy [32]byte
			rand.Read(entropy[:])
			return nil, input, store.write(ctx, input, base64.RawURLEncoding.EncodeToString(entropy[:]), false)
		})
	mcp.AddTool(server, &mcp.Tool{Name: "list_secrets", Description: "List secret key paths in the specified SOPS file without decrypting values."},
		func(_ context.Context, _ *mcp.CallToolRequest, input fileInput) (*mcp.CallToolResult, listOutput, error) {
			keys, err := listSecrets(input.File)
			return nil, listOutput{Keys: keys}, err
		})
	return server
}

func run() error {
	identity := os.Getenv("SOPS_AGE_KEY_FILE")
	if !filepath.IsAbs(identity) {
		return errors.New("set SOPS_AGE_KEY_FILE to an absolute path")
	}
	// #nosec G703 -- The operator configures the absolute identity path at startup.
	if info, err := os.Stat(identity); err != nil || !info.Mode().IsRegular() {
		return errors.New("SOPS_AGE_KEY_FILE must name an accessible regular file")
	}
	sops, err := exec.LookPath("sops")
	if err != nil {
		return errors.New("sops executable not found")
	}
	store := &secretStore{sops: sops}
	return newServer(store).Run(context.Background(), &mcp.StdioTransport{})
}

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}
