package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"

	"go.yaml.in/yaml/v3"
)

var keyPattern = regexp.MustCompile(`^[a-zA-Z0-9_][a-zA-Z0-9_.-]*$`)

type secretStore struct {
	sops string
	mu   sync.Mutex
}

func fileFormat(path string) (string, error) {
	if path == "" || strings.ContainsRune(path, 0) {
		return "", errors.New("file must be a nonempty filesystem path")
	}
	switch filepath.Ext(path) {
	case ".yaml", ".yml":
		return "yaml", nil
	case ".json":
		return "json", nil
	default:
		return "", errors.New("file must have a .yaml, .yml, or .json extension")
	}
}

func openFileDirectory(path string) (*os.Root, string, error) {
	absolute, err := filepath.Abs(path)
	if err != nil {
		return nil, "", errors.New("cannot resolve the requested file path")
	}
	// The MCP caller selects the directory. Use a directory handle for the
	// subsequent read and atomic publish operations.
	// #nosec G703 -- Access to caller-selected paths is the tool's interface.
	directory, err := os.OpenRoot(filepath.Dir(absolute))
	if err != nil {
		return nil, "", errors.New("cannot open the requested file directory")
	}
	return directory, filepath.Base(absolute), nil
}

func readEncryptedFile(directory *os.Root, path string) ([]byte, error) {
	info, err := directory.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, errors.New("file must be a regular file")
	}
	return directory.ReadFile(path)
}

func parseDocument(data []byte) (*yaml.Node, error) {
	var document, extra yaml.Node
	decoder := yaml.NewDecoder(bytes.NewReader(data))
	if err := decoder.Decode(&document); err != nil || len(document.Content) != 1 ||
		document.Content[0].Kind != yaml.MappingNode || !errors.Is(decoder.Decode(&extra), io.EOF) {
		return nil, errors.New("expected a single SOPS mapping document")
	}
	mapping := document.Content[0]
	if metadata := lookup(mapping, "sops"); metadata == nil || metadata.Kind != yaml.MappingNode ||
		!isEncrypted(lookup(metadata, "mac")) {
		return nil, errors.New("file is missing SOPS metadata")
	}
	if err := validateMapping(mapping, true); err != nil {
		return nil, err
	}
	return mapping, nil
}

func validateMapping(mapping *yaml.Node, topLevel bool) error {
	seen := make(map[string]bool)
	for i := 0; i < len(mapping.Content); i += 2 {
		key, value := mapping.Content[i], mapping.Content[i+1]
		if key.Kind != yaml.ScalarNode || key.Tag != "!!str" || seen[key.Value] {
			return errors.New("unsupported mapping key or duplicate key")
		}
		seen[key.Value] = true
		if topLevel && key.Value == "sops" {
			continue
		}
		if value.Kind == yaml.AliasNode {
			return errors.New("YAML aliases are unsupported")
		}
		if value.Kind == yaml.MappingNode {
			if err := validateMapping(value, false); err != nil {
				return err
			}
		}
	}
	return nil
}

func lookup(mapping *yaml.Node, key string) *yaml.Node {
	for i := 0; i < len(mapping.Content); i += 2 {
		if mapping.Content[i].Value == key {
			return mapping.Content[i+1]
		}
	}
	return nil
}

func isEncrypted(node *yaml.Node) bool {
	return node != nil && node.Kind == yaml.ScalarNode && strings.HasPrefix(node.Value, "ENC[AES256_GCM,") && strings.HasSuffix(node.Value, "]")
}

func encryptedKeys(mapping *yaml.Node, prefix []string, result *[][]string) {
	for i := 0; i < len(mapping.Content); i += 2 {
		key, value := mapping.Content[i].Value, mapping.Content[i+1]
		if len(prefix) == 0 && key == "sops" {
			continue
		}
		path := append(slices.Clone(prefix), key)
		if value.Kind == yaml.MappingNode {
			encryptedKeys(value, path, result)
		} else if isEncrypted(value) {
			*result = append(*result, path)
		}
	}
}

func listSecrets(path string) ([][]string, error) {
	if _, err := fileFormat(path); err != nil {
		return nil, err
	}
	directory, name, err := openFileDirectory(path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = directory.Close() }()
	data, err := readEncryptedFile(directory, name)
	if err != nil {
		return nil, errors.New("cannot read the requested file")
	}
	doc, err := parseDocument(data)
	if err != nil {
		return nil, err
	}
	keys := make([][]string, 0)
	encryptedKeys(doc, nil, &keys)
	return keys, nil
}

func targetValue(mapping *yaml.Node, path []string) (*yaml.Node, error) {
	for _, key := range path {
		if mapping.Kind != yaml.MappingNode {
			return nil, errors.New("a parent key is not a mapping")
		}
		mapping = lookup(mapping, key)
		if mapping == nil {
			return nil, nil
		}
	}
	return mapping, nil
}

func (s *secretStore) write(ctx context.Context, target targetInput, value string, overwrite bool) error {
	format, err := fileFormat(target.File)
	if err != nil {
		return err
	}
	if len(target.Key) == 0 || target.Key[0] == "sops" {
		return errors.New("key must identify a secret outside SOPS metadata")
	}
	for _, key := range target.Key {
		if !keyPattern.MatchString(key) {
			return errors.New("secret key components contain unsupported characters")
		}
	}
	if value == "" {
		return errors.New("secret value must not be empty")
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	directory, name, err := openFileDirectory(target.File)
	if err != nil {
		return err
	}
	defer func() { _ = directory.Close() }()
	old, err := readEncryptedFile(directory, name)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return errors.New("cannot read the requested file")
	}
	exists := err == nil
	if exists {
		doc, err := parseDocument(old)
		if err != nil {
			return err
		}
		current, err := targetValue(doc, target.Key)
		if err != nil {
			return err
		}
		if current != nil && (!overwrite || !isEncrypted(current) || !strings.HasSuffix(current.Value, ",type:str]")) {
			return errors.New("key already exists or is not a replaceable encrypted string")
		}
	}

	target.File = filepath.Join(directory.Name(), name)
	output, err := s.encrypt(ctx, target, format, old, value, exists)
	if err != nil {
		return err
	}
	doc, err := parseDocument(output)
	if err != nil {
		return errors.New("SOPS did not produce a valid encrypted document")
	}
	node, err := targetValue(doc, target.Key)
	if err != nil || !isEncrypted(node) || !strings.HasSuffix(node.Value, ",type:str]") ||
		node.Value == value {
		return errors.New("SOPS did not encrypt the requested key; check your creation rules")
	}
	return publish(directory, name, old, output, exists)
}

func (s *secretStore) encrypt(ctx context.Context, target targetInput, format string, old []byte, value string, exists bool) ([]byte, error) {
	var cmd *exec.Cmd
	if exists {
		dir, err := os.MkdirTemp("", "sops-mcp-")
		if err != nil {
			return nil, errors.New("cannot create working directory")
		}
		defer func() { _ = os.RemoveAll(dir) }()
		path := filepath.Join(dir, "encrypted."+format)
		if err := os.WriteFile(path, old, 0600); err != nil {
			return nil, errors.New("cannot stage encrypted file")
		}
		var index strings.Builder
		for _, key := range target.Key {
			fmt.Fprintf(&index, "[%q]", key)
		}
		data, err := json.Marshal(value)
		if err != nil {
			return nil, errors.New("cannot encode secret")
		}
		// #nosec G204 -- The executable is resolved at startup, the file is private, and key components are validated.
		cmd = exec.CommandContext(ctx, s.sops, "set", "--value-stdin", path, index.String())
		cmd.Stdin = bytes.NewReader(data)
		if err := cmd.Run(); err != nil {
			return nil, errors.New("SOPS could not update the file")
		}
		// #nosec G304 -- The path is constructed inside the private temporary directory.
		return os.ReadFile(path)
	}

	var input any = value
	for i := len(target.Key) - 1; i >= 0; i-- {
		input = map[string]any{target.Key[i]: input}
	}
	data, err := json.Marshal(input)
	if err != nil {
		return nil, errors.New("cannot encode secret")
	}
	// #nosec G204 -- The executable is resolved at startup and the validated file is passed as a single option value.
	cmd = exec.CommandContext(ctx, s.sops, "encrypt", "--input-type", "json", "--output-type", format,
		"--filename-override", target.File)
	cmd.Dir = filepath.Dir(target.File)
	cmd.Stdin = bytes.NewReader(data)
	output, err := cmd.Output()
	if err != nil {
		return nil, errors.New("SOPS could not encrypt the new file; check your creation rules")
	}
	return output, nil
}

func publish(directory *os.Root, path string, old, output []byte, exists bool) error {
	var nonce [16]byte
	rand.Read(nonce[:])
	stage := ".sops-mcp-" + hex.EncodeToString(nonce[:])
	file, err := directory.OpenFile(stage, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return errors.New("cannot stage output in the target directory")
	}
	defer func() { _ = directory.Remove(stage) }()
	_, writeErr := file.Write(output)
	closeErr := file.Close()
	if writeErr != nil || closeErr != nil {
		return errors.New("cannot write encrypted output")
	}
	if !exists {
		if err := directory.Link(stage, path); err != nil {
			return errors.New("cannot publish new file")
		}
		return nil
	}
	current, err := readEncryptedFile(directory, path)
	if err != nil || !bytes.Equal(current, old) {
		return errors.New("file changed while processing")
	}
	if err := directory.Rename(stage, path); err != nil {
		return errors.New("cannot replace encrypted file")
	}
	return nil
}
