package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	workspacev1 "github.com/lon9/minerva/proto/paas/workspace/v1"
)

func outputsOf(stdout string) []*workspacev1.GetExecResponse {
	return []*workspacev1.GetExecResponse{exited(0, stdout)}
}

// player is the fake claude program: it speaks the parts of stream-json the engine reads and
// calls the tools over MCP. The events have the form seen from claude 2.1.327.
type player struct {
	dir     string
	config  mcpConfig
	session *mcp.ClientSession
	replies int
}

type mcpConfig struct {
	Servers map[string]struct {
		Type    string            `json:"type"`
		URL     string            `json:"url"`
		Headers map[string]string `json:"headers"`
	} `json:"mcpServers"`
}

type withHeaders map[string]string

func (h withHeaders) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	for name, value := range h {
		r.Header.Set(name, value)
	}
	return http.DefaultTransport.RoundTrip(r)
}

func playClaude(scenario, dir string) int {
	p := &player{dir: dir}
	if err := p.play(scenario); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	return 0
}

func (p *player) keep(name, content string) error {
	// Written whole, as the test may wait for the file.
	temporary := filepath.Join(p.dir, name+".new")
	if err := os.WriteFile(temporary, []byte(content), 0o600); err != nil {
		return err
	}
	return os.Rename(temporary, filepath.Join(p.dir, name))
}

func (p *player) play(scenario string) error {
	if scenario == "exits" {
		return fmt.Errorf("cannot start")
	}
	stdin, err := io.ReadAll(os.Stdin)
	if err != nil {
		return err
	}
	entries, err := os.ReadDir(".")
	if err != nil {
		return err
	}
	var held []string
	for _, entry := range entries {
		held = append(held, entry.Name())
	}
	for name, content := range map[string]string{
		"stdin": string(stdin), "args": strings.Join(os.Args[1:], "\x00") + "\x00",
		"env": strings.Join(os.Environ(), "\n") + "\n", "cwd": strings.Join(held, " "),
		"pid": strconv.Itoa(os.Getpid()),
	} {
		if err := p.keep(name, content); err != nil {
			return err
		}
	}
	system, err := os.ReadFile(os.Args[slices.Index(os.Args, "--system-prompt-file")+1])
	if err != nil {
		return err
	}
	if err := p.keep("system", string(system)); err != nil {
		return err
	}
	if err := p.connect(); err != nil {
		return err
	}
	p.emit(`{"type":"system","subtype":"init"}`)
	return p.act(scenario)
}

func (p *player) connect() error {
	data, err := os.ReadFile(os.Args[slices.Index(os.Args, "--mcp-config")+1])
	if err != nil {
		return err
	}
	if err := json.Unmarshal(data, &p.config); err != nil {
		return err
	}
	server := p.config.Servers["agent"]
	if server.Type != "http" {
		return fmt.Errorf("server type %q", server.Type)
	}
	p.session, err = mcp.NewClient(&mcp.Implementation{Name: "fake", Version: "0"}, nil).Connect(context.Background(),
		&mcp.StreamableClientTransport{Endpoint: server.URL, HTTPClient: &http.Client{Transport: withHeaders(server.Headers)}}, nil)
	if err != nil {
		return err
	}
	listed, err := p.session.ListTools(context.Background(), nil)
	if err != nil {
		return err
	}
	var names []string
	for _, tool := range listed.Tools {
		names = append(names, tool.Name)
	}
	slices.Sort(names)
	return p.keep("tools", strings.Join(names, " "))
}

func (p *player) emit(lines ...string) {
	for _, line := range lines {
		fmt.Println(line)
	}
}

// reply is one answer of the model that calls tools. As in the real program, a tool runs before
// the end of the reply is reported.
func (p *player) reply(in, cached, out int, calls ...*mcp.CallToolParams) (string, error) {
	p.replies++
	p.emit(fmt.Sprintf(`{"type":"stream_event","parent_tool_use_id":null,"event":{"type":"message_start","message":{"id":"m%d","usage":{"input_tokens":%d,"cache_creation_input_tokens":0,"cache_read_input_tokens":%d,"output_tokens":1}}}}`, p.replies, in, cached))
	var results bytes.Buffer
	for i, call := range calls {
		p.emit(
			fmt.Sprintf(`{"type":"stream_event","event":{"type":"content_block_start","index":%d,"content_block":{"type":"tool_use","name":"mcp__agent__%s"}}}`, i, call.Name),
			fmt.Sprintf(`{"type":"assistant","message":{"id":"m%d","usage":{"input_tokens":%d,"cache_read_input_tokens":%d,"output_tokens":1}}}`, p.replies, in, cached))
		// So that the engine has read the events before the call arrives.
		time.Sleep(20 * time.Millisecond)
		result, err := p.session.CallTool(context.Background(), call)
		if err != nil {
			return "", err
		}
		for _, content := range result.Content {
			if text, ok := content.(*mcp.TextContent); ok {
				results.WriteString(text.Text)
			}
		}
	}
	p.emit(
		fmt.Sprintf(`{"type":"stream_event","event":{"type":"message_delta","usage":{"input_tokens":%d,"cache_creation_input_tokens":null,"cache_read_input_tokens":%d,"output_tokens":%d}}}`, in, cached, out),
		`{"type":"stream_event","event":{"type":"message_stop"}}`)
	return results.String(), nil
}

func tool(name string, arguments map[string]any) *mcp.CallToolParams {
	return &mcp.CallToolParams{Name: name, Arguments: arguments}
}

var (
	callFinish  = tool("finish", map[string]any{"title": "Fix it", "summary": "Done."})
	callAsk     = tool("ask_human", map[string]any{"question": "A or B?", "progress": "Found it."})
	callCommand = tool("run_command", map[string]any{"command": "go test ./..."})
)

// startChild leaves a process that ignores that its parent ends.
func (p *player) startChild() error {
	child := exec.Command("sleep", "60")
	child.Stdout, child.Stderr = os.Stdout, os.Stderr
	if err := child.Start(); err != nil {
		return err
	}
	return p.keep("child", fmt.Sprint(child.Process.Pid))
}

func (p *player) act(scenario string) error {
	switch scenario {
	case "works":
		result, err := p.reply(10, 5, 20, callCommand)
		if err != nil {
			return err
		}
		if err := p.keep("result", result); err != nil {
			return err
		}
		if _, err := p.reply(1, 30, 4, callFinish); err != nil {
			return err
		}
		time.Sleep(time.Minute) // the engine stops it
	case "finishes twice":
		result, err := p.reply(10, 5, 20, callFinish)
		if err != nil {
			return err
		}
		if err := p.keep("result", result); err != nil {
			return err
		}
		if _, err := p.reply(1, 30, 4, callFinish); err != nil {
			return err
		}
		time.Sleep(time.Minute) // the engine stops it
	case "asks":
		result, err := p.reply(10, 5, 20, callAsk)
		if err != nil {
			return err
		}
		if err := p.keep("result", result); err != nil {
			return err
		}
		time.Sleep(time.Minute) // the engine stops it
	case "reviews":
		if _, err := p.reply(10, 5, 20, tool("read_diff", map[string]any{})); err != nil {
			return err
		}
		_, err := p.reply(1, 1, 1, tool("submit_review", map[string]any{"findings": []map[string]any{{"severity": "minor", "file": "a.go", "problem": "p"}}}))
		return err
	case "plans":
		if _, err := p.reply(10, 5, 20, tool("list_files", map[string]any{})); err != nil {
			return err
		}
		_, err := p.reply(1, 1, 1, tool("submit_proposals", map[string]any{"proposals": []map[string]any{{"file": "a.go", "title": "t", "problem": "p", "test": "x"}}}))
		return err
	case "finishes at once":
		_, err := p.reply(10, 5, 20, callFinish)
		return err
	case "never finishes":
		for {
			if _, err := p.reply(10, 5, 20, callCommand); err != nil {
				return err
			}
		}
	case "finishes badly":
		for {
			if _, err := p.reply(10, 5, 20, tool("finish", map[string]any{"title": ""})); err != nil {
				return err
			}
		}
	case "only talks":
		if _, err := p.reply(10, 5, 20); err != nil {
			return err
		}
		p.emit(`{"type":"result","subtype":"success","is_error":false,"result":"sentinel-model-text"}`)
	case "fails":
		p.emit(`{"type":"result","subtype":"success","is_error":true,"result":"Invalid API key"}`)
		os.Exit(1)
	case "replies outside the stream":
		p.emit(`{"type":"assistant","message":{"id":"uncounted","model":"a-model"}}`)
		time.Sleep(time.Minute)
	case "prints without end":
		// The engine closes the pipe or stops the program.
		_, _ = os.Stdout.WriteString(strings.Repeat("x", maxEventBytes+1))
		signal.Ignore(syscall.SIGPIPE)
		time.Sleep(time.Minute)
	case "prints the credential":
		secret := os.Getenv("CLAUDE_CODE_OAUTH_TOKEN")
		// The cut falls into the credential.
		return errors.New(secret + strings.Repeat("x", maxStderrBytes-len(secret)/2))
	case "fails with the credential":
		secret := os.Getenv("CLAUDE_CODE_OAUTH_TOKEN")
		text := strings.Repeat("x", maxFailureRunes-len("claude failed: ")-len(secret)/2) + secret
		p.emit(fmt.Sprintf(`{"type":"result","is_error":true,"result":%q}`, text))
	case "waits for the usage limit":
		p.emit(`{"type":"system","subtype":"api_retry","error":"rate_limit","usage_limit":{"resets_at":1}}`)
		time.Sleep(time.Minute)
	case "reports no usage":
		_, err := p.session.CallTool(context.Background(), callFinish)
		return err
	case "hangs":
		if err := p.startChild(); err != nil {
			return err
		}
		time.Sleep(time.Minute)
	case "crashes and leaves a child":
		if err := p.startChild(); err != nil {
			return err
		}
		return fmt.Errorf("crashed")
	case "calls without the password":
		var statuses []string
		for _, authorization := range []string{"", "Bearer wrong"} {
			request, err := http.NewRequest(http.MethodPost, p.config.Servers["agent"].URL, strings.NewReader("{}"))
			if err != nil {
				return err
			}
			request.Header.Set("Authorization", authorization)
			response, err := http.DefaultClient.Do(request)
			if err != nil {
				return err
			}
			_ = response.Body.Close()
			statuses = append(statuses, fmt.Sprint(response.StatusCode))
		}
		if err := p.keep("statuses", strings.Join(statuses, " ")); err != nil {
			return err
		}
		_, err := p.reply(1, 1, 1, callFinish)
		return err
	default:
		return fmt.Errorf("no scenario %q", scenario)
	}
	return nil
}
