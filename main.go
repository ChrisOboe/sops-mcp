// Command sops-mcp serves file-scoped SOPS tools over MCP.
package main

import (
	"context"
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

type listOutput struct {
	Keys [][]string `json:"keys"`
}

func newServer(store *secretStore) *mcp.Server {
	server := mcp.NewServer(&mcp.Implementation{Name: "sops-mcp", Version: "0.1.0"}, nil)
	mcp.AddTool(server, &mcp.Tool{Name: "generate_secret", Description: "Generate and encrypt a random secret without returning its value."},
		func(ctx context.Context, _ *mcp.CallToolRequest, input targetInput) (*mcp.CallToolResult, targetInput, error) {
			return nil, input, store.generate(ctx, input)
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
