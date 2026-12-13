package tui

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"unicode/utf16"
)

type lspPosition struct {
	Line      int `json:"line"`
	Character int `json:"character"`
}

type lspCompletion struct {
	Label, Detail, InsertText string
	InsertTextFormat          int
	AdditionalTextEdits       []json.RawMessage
	TextEdit                  *struct {
		NewText string
		Range   *struct{ Start, End lspPosition }
	}
}

func requestPostgresCompletions(ctx context.Context, text string, cursor int) ([]completionItem, error) {
	dir, err := os.MkdirTemp("", "lazydb-pgls-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	const config = `{"db":{"allowStatementExecutionsAgainst":[]},"typecheck":{"enabled":false},"splinter":{"enabled":false},"plpgsqlCheck":{"enabled":false}}`
	if err := os.WriteFile(filepath.Join(dir, "postgres-language-server.jsonc"), []byte(config), 0600); err != nil {
		return nil, err
	}
	cmd := exec.CommandContext(ctx, "postgres-language-server", "lsp-proxy", "--config-path", dir, "--log-path", dir)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "PGLS_LOG_LEVEL=off")
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	defer stdin.Close()
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	defer stdout.Close()
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	defer func() { _ = cmd.Process.Kill(); _ = cmd.Wait() }()
	return readPostgresCompletions(stdin, stdout, dir, text, cursor)
}

func readPostgresCompletions(out io.Writer, in io.Reader, dir, text string, cursor int) ([]completionItem, error) {
	send := func(id int, method string, params any) error {
		message := map[string]any{"jsonrpc": "2.0", "method": method, "params": params}
		if id != 0 {
			message["id"] = id
		}
		body, err := json.Marshal(message)
		if err != nil {
			return err
		}
		_, err = fmt.Fprintf(out, "Content-Length: %d\r\n\r\n%s", len(body), body)
		return err
	}
	reader := bufio.NewReader(in)
	response := func(id int) (json.RawMessage, error) {
		for {
			var size int
			for {
				line, err := reader.ReadSlice('\n')
				if err != nil {
					return nil, err
				}
				header := strings.TrimSpace(string(line))
				if header == "" {
					break
				}
				key, value, _ := strings.Cut(header, ":")
				if strings.EqualFold(key, "Content-Length") {
					size, err = strconv.Atoi(strings.TrimSpace(value))
					if err != nil || size < 1 || size > 16<<20 {
						return nil, errors.New("invalid LSP message size")
					}
				}
			}
			if size == 0 {
				return nil, errors.New("missing LSP message size")
			}
			body := make([]byte, size)
			if _, err := io.ReadFull(reader, body); err != nil {
				return nil, err
			}
			var msg struct {
				ID            json.RawMessage
				Method        string
				Result, Error json.RawMessage
			}
			if err := json.Unmarshal(body, &msg); err != nil {
				return nil, err
			}
			if msg.Method != "" && len(msg.ID) > 0 {
				body, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": msg.ID, "error": map[string]any{"code": -32601, "message": "Method not supported"}})
				if _, err := fmt.Fprintf(out, "Content-Length: %d\r\n\r\n%s", len(body), body); err != nil {
					return nil, err
				}
			} else if string(msg.ID) == strconv.Itoa(id) {
				if len(msg.Error) > 0 && string(msg.Error) != "null" {
					return nil, errors.New("language server rejected completion request")
				}
				return msg.Result, nil
			}
		}
	}
	uri := func(path string) string { return (&url.URL{Scheme: "file", Path: filepath.ToSlash(path)}).String() }
	document := uri(filepath.Join(dir, "query.sql"))
	if err := send(1, "initialize", map[string]any{"processId": os.Getpid(), "rootUri": uri(dir), "capabilities": map[string]any{}}); err != nil {
		return nil, err
	}
	if _, err := response(1); err != nil {
		return nil, err
	}
	if err := send(0, "initialized", struct{}{}); err != nil {
		return nil, err
	}
	if err := send(0, "textDocument/didOpen", map[string]any{"textDocument": map[string]any{"uri": document, "languageId": "sql", "version": 1, "text": text}}); err != nil {
		return nil, err
	}
	before := text[:cursor]
	line := before[strings.LastIndexByte(before, '\n')+1:]
	pos := lspPosition{strings.Count(before, "\n"), len(utf16.Encode([]rune(line)))}
	if err := send(2, "textDocument/completion", map[string]any{"textDocument": map[string]string{"uri": document}, "position": pos}); err != nil {
		return nil, err
	}
	body, err := response(2)
	if err != nil {
		return nil, err
	}
	return decodePostgresCompletions(body, line, pos)
}

func decodePostgresCompletions(body json.RawMessage, line string, pos lspPosition) ([]completionItem, error) {
	var result struct{ Items []lspCompletion }
	if err := json.Unmarshal(body, &result); err != nil {
		if err := json.Unmarshal(body, &result.Items); err != nil {
			return nil, err
		}
	}
	var items []completionItem
	for _, item := range result.Items {
		if item.InsertTextFormat == 2 || len(item.AdditionalTextEdits) > 0 {
			continue
		}
		text := item.InsertText
		replace := -1
		if edit := item.TextEdit; edit != nil {
			if edit.Range == nil || edit.Range.End != pos || edit.Range.Start.Line != pos.Line {
				continue
			}
			start := edit.Range.Start.Character
			if start < 0 || start > pos.Character {
				continue
			}
			units := 0
			for _, r := range line {
				if units >= start {
					break
				}
				units += utf16.RuneLen(r)
			}
			if units != start {
				continue
			}
			replace = len(utf16.Decode(utf16.Encode([]rune(line))[start:]))
			text = edit.NewText
		} else if text == "" {
			text = item.Label
		}
		if text == "" || strings.ContainsAny(text, "\r\n\x00\x1b") {
			continue
		}
		label := item.Label + " · PGLS"
		if item.Detail != "" {
			label += " · " + item.Detail
		}
		items = append(items, completionItem{text: text, label: label, replace: replace})
	}
	return items, nil
}
