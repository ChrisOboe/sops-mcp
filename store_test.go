package main

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestFileFormat(t *testing.T) {
	for _, path := range []string{"", ".", "file\x00.yaml", "other.txt"} {
		if _, err := fileFormat(path); err == nil {
			t.Errorf("fileFormat(%q) accepted an invalid file path", path)
		}
	}
	for path, want := range map[string]string{"repo/nested/secret.yml": "yaml", "secret.json": "json", "/outside/secrets.yaml": "yaml", "../outside/secrets.json": "json"} {
		if got, err := fileFormat(path); err != nil || got != want {
			t.Errorf("fileFormat(%q) = %q, %v; want %q", path, got, err, want)
		}
	}
}

func TestMCPWithSOPS(t *testing.T) {
	sops, err := exec.LookPath("sops")
	if err != nil {
		t.Skip("sops is required for integration tests")
	}
	keygen, err := exec.LookPath("age-keygen")
	if err != nil {
		t.Skip("age-keygen is required for integration tests")
	}
	dir := t.TempDir()
	identity := filepath.Join(dir, "identity.txt")
	// #nosec G204 -- The executable is resolved from the test PATH and the identity lives under t.TempDir.
	if out, err := exec.CommandContext(t.Context(), keygen, "-o", identity).CombinedOutput(); err != nil {
		t.Fatalf("age-keygen: %v: %s", err, out)
	}
	// #nosec G204 -- The executable is resolved from the test PATH and the identity lives under t.TempDir.
	out, err := exec.CommandContext(t.Context(), keygen, "-y", identity).Output()
	if err != nil {
		t.Fatal(err)
	}
	recipient := strings.TrimSpace(string(out))
	t.Setenv("SOPS_AGE_KEY_FILE", identity)
	policy := "creation_rules:\n  - path_regex: ^secrets[.]ya?ml$\n    age: " + recipient +
		"\n    unencrypted_suffix: _clear\n  - path_regex: ^secrets[.]json$\n    age: " + recipient + "\n"
	if err := os.WriteFile(filepath.Join(dir, ".sops.yaml"), []byte(policy), 0600); err != nil {
		t.Fatal(err)
	}
	t.Chdir(dir)
	server := newServer(&secretStore{sops: sops})
	serverTransport, clientTransport := mcp.NewInMemoryTransports()
	serverSession, err := server.Connect(t.Context(), serverTransport, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = serverSession.Close() })
	client := mcp.NewClient(&mcp.Implementation{Name: "integration-test", Version: "0.1.0"}, nil)
	session, err := client.Connect(t.Context(), clientTransport, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = session.Close() })
	tools, err := session.ListTools(t.Context(), nil)
	if err != nil || len(tools.Tools) != 3 {
		t.Fatalf("expected exactly three MCP tools: %v, %v", tools, err)
	}

	call := func(name string, args map[string]any, wantError bool) []byte {
		t.Helper()
		result, err := session.CallTool(t.Context(), &mcp.CallToolParams{Name: name, Arguments: args})
		if err != nil || result.IsError != wantError {
			t.Fatalf("%s: expected tool error %t, got %v, %v", name, wantError, result, err)
		}
		out, err := json.Marshal(result)
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	const file = "secrets.yaml"
	const supplied = "input-value-should-not-leak"
	key := []string{"service", "token"}
	first := call("write_secret", map[string]any{"file": file, "key": key, "value": supplied}, false)
	if bytes.Contains(first, []byte(supplied)) {
		t.Fatal("write response contains the supplied secret")
	}
	call("write_secret", map[string]any{"file": file, "key": key, "value": "duplicate"}, true)
	call("write_secret", map[string]any{"file": file, "key": key, "value": supplied, "overwrite": true}, false)
	call("write_secret", map[string]any{"file": file, "key": []string{"ignored_clear"}, "value": "rejected"}, true)
	call("generate_secret", map[string]any{"file": file, "key": []string{"random"}}, false)
	call("generate_secret", map[string]any{"file": file, "key": []string{"random"}}, true)
	call("list_secrets", map[string]any{"file": "missing.yaml"}, true)
	contents, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(contents, []byte(supplied)) || bytes.Contains(contents, []byte("ignored_clear")) {
		t.Fatal("encrypted file contains plaintext or an excluded key")
	}

	// #nosec G204 -- The test decrypts its own fixture under t.TempDir with the executable from the test PATH.
	decrypt := exec.CommandContext(t.Context(), sops, "decrypt", "--output-type", "json", filepath.Join(dir, file))
	data, err := decrypt.Output()
	if err != nil {
		t.Fatal(err)
	}
	var plain struct {
		Service map[string]string
		Random  string
	}
	if err := json.Unmarshal(data, &plain); err != nil || plain.Service["token"] != supplied {
		t.Fatal("supplied value did not round-trip")
	}
	decoded, err := base64.RawURLEncoding.DecodeString(plain.Random)
	if err != nil || len(decoded) != 32 {
		t.Fatal("generated value is not a base64url-encoded 32-byte string")
	}
	t.Setenv("SOPS_AGE_KEY_FILE", filepath.Join(dir, "missing-key"))
	listed := call("list_secrets", map[string]any{"file": filepath.Join(dir, file)}, false)
	if bytes.Contains(listed, []byte(supplied)) || bytes.Contains(listed, []byte(plain.Random)) {
		t.Fatal("list response contains a secret value")
	}
	var result struct {
		StructuredContent listOutput
	}
	if err := json.Unmarshal(listed, &result); err != nil {
		t.Fatal(err)
	}
	if want := [][]string{key, {"random"}}; !reflect.DeepEqual(result.StructuredContent.Keys, want) {
		t.Fatalf("listed keys = %v; want %v", result.StructuredContent.Keys, want)
	}
	outside := t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, ".sops.yaml"), []byte(policy), 0600); err != nil {
		t.Fatal(err)
	}
	outsideFile := filepath.Join(outside, "secrets.json")
	call("generate_secret", map[string]any{"file": outsideFile, "key": []string{"token"}}, false)
	call("list_secrets", map[string]any{"file": outsideFile}, false)
	call("generate_secret", map[string]any{"file": "unknown.json", "key": []string{"token"}}, true)
	if _, err := os.Stat("unknown.json"); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal("encryption failure left a target file")
	}
}
