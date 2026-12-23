package cmd

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/kubeshark/kubeshark/config"
)

func newTestMCPServer() *mcpServer {
	return &mcpServer{httpClient: &http.Client{}, stdin: &bytes.Buffer{}, stdout: &bytes.Buffer{}}
}

func sendRequest(s *mcpServer, method string, id any, params any) string {
	req := jsonRPCRequest{
		JSONRPC: "2.0",
		ID:      id,
		Method:  method,
	}
	if params != nil {
		paramsBytes, _ := json.Marshal(params)
		req.Params = paramsBytes
	}

	s.handleRequest(&req)

	output := s.stdout.(*bytes.Buffer).String()
	s.stdout.(*bytes.Buffer).Reset()
	return output
}

func parseResponse(t *testing.T, output string) jsonRPCResponse {
	var resp jsonRPCResponse
	if err := json.Unmarshal([]byte(strings.TrimSpace(output)), &resp); err != nil {
		t.Fatalf("Failed to parse response: %v\nOutput: %s", err, output)
	}
	return resp
}

func TestMCP_Initialize(t *testing.T) {
	s := newTestMCPServer()
	resp := parseResponse(t, sendRequest(s, "initialize", 1, nil))

	if resp.ID != float64(1) || resp.Error != nil {
		t.Fatalf("Expected ID 1 with no error, got ID=%v, error=%v", resp.ID, resp.Error)
	}

	result := resp.Result.(map[string]any)
	if result["protocolVersion"] != "2024-11-05" {
		t.Errorf("Expected protocolVersion 2024-11-05, got %v", result["protocolVersion"])
	}
	if result["serverInfo"].(map[string]any)["name"] != "kubeshark-mcp" {
		t.Error("Expected server name kubeshark-mcp")
	}
	if !strings.Contains(result["instructions"].(string), "check_kubeshark_status") {
		t.Error("Instructions should mention check_kubeshark_status")
	}
	if _, ok := result["capabilities"].(map[string]any)["prompts"]; !ok {
		t.Error("Expected prompts capability")
	}
}

func TestMCP_Ping(t *testing.T) {
	resp := parseResponse(t, sendRequest(newTestMCPServer(), "ping", 42, nil))
	if resp.ID != float64(42) || resp.Error != nil || len(resp.Result.(map[string]any)) != 0 {
		t.Errorf("Expected ID 42, no error, empty result")
	}
}

func TestMCP_InitializedNotification(t *testing.T) {
	s := newTestMCPServer()
	for _, method := range []string{"initialized", "notifications/initialized"} {
		if output := sendRequest(s, method, nil, nil); output != "" {
			t.Errorf("Expected no output for %s, got: %s", method, output)
		}
	}
}

func TestMCP_UnknownMethod(t *testing.T) {
	resp := parseResponse(t, sendRequest(newTestMCPServer(), "unknown/method", 1, nil))
	if resp.Error == nil || resp.Error.Code != -32601 {
		t.Fatalf("Expected error code -32601, got %v", resp.Error)
	}
}

func TestMCP_PromptsList(t *testing.T) {
	resp := parseResponse(t, sendRequest(newTestMCPServer(), "prompts/list", 1, nil))
	if resp.Error != nil {
		t.Fatalf("Unexpected error: %v", resp.Error)
	}
	prompts := resp.Result.(map[string]any)["prompts"].([]any)
	if len(prompts) != 1 || prompts[0].(map[string]any)["name"] != "kubeshark_usage" {
		t.Error("Expected 1 prompt named 'kubeshark_usage'")
	}
}

func TestMCP_PromptsGet(t *testing.T) {
	resp := parseResponse(t, sendRequest(newTestMCPServer(), "prompts/get", 1, map[string]any{"name": "kubeshark_usage"}))
	if resp.Error != nil {
		t.Fatalf("Unexpected error: %v", resp.Error)
	}
	messages := resp.Result.(map[string]any)["messages"].([]any)
	if len(messages) == 0 {
		t.Fatal("Expected at least one message")
	}
	text := messages[0].(map[string]any)["content"].(map[string]any)["text"].(string)
	for _, phrase := range []string{"check_kubeshark_status", "start_kubeshark", "stop_kubeshark"} {
		if !strings.Contains(text, phrase) {
			t.Errorf("Prompt should contain '%s'", phrase)
		}
	}
}

func TestMCP_PromptsGet_UnknownPrompt(t *testing.T) {
	resp := parseResponse(t, sendRequest(newTestMCPServer(), "prompts/get", 1, map[string]any{"name": "unknown"}))
	if resp.Error == nil || resp.Error.Code != -32602 {
		t.Fatalf("Expected error code -32602, got %v", resp.Error)
	}
}

func TestMCP_ToolsList_CLIOnly(t *testing.T) {
	resp := parseResponse(t, sendRequest(newTestMCPServer(), "tools/list", 1, nil))
	if resp.Error != nil {
		t.Fatalf("Unexpected error: %v", resp.Error)
	}
	tools := resp.Result.(map[string]any)["tools"].([]any)
	// Should have check_kubeshark_status + get_file_url + download_file = 3 tools
	if len(tools) != 3 {
		t.Errorf("Expected 3 tools, got %d", len(tools))
	}
	toolNames := make(map[string]bool)
	for _, tool := range tools {
		toolNames[tool.(map[string]any)["name"].(string)] = true
	}
	for _, expected := range []string{"check_kubeshark_status", "get_file_url", "download_file"} {
		if !toolNames[expected] {
			t.Errorf("Missing expected tool: %s", expected)
		}
	}
}

func TestMCP_ToolsList_WithDestructive(t *testing.T) {
	s := &mcpServer{httpClient: &http.Client{}, stdin: &bytes.Buffer{}, stdout: &bytes.Buffer{}, allowDestructive: true}
	resp := parseResponse(t, sendRequest(s, "tools/list", 1, nil))
	if resp.Error != nil {
		t.Fatalf("Unexpected error: %v", resp.Error)
	}
	tools := resp.Result.(map[string]any)["tools"].([]any)
	toolNames := make(map[string]bool)
	for _, tool := range tools {
		toolNames[tool.(map[string]any)["name"].(string)] = true
	}
	for _, expected := range []string{"check_kubeshark_status", "start_kubeshark", "stop_kubeshark"} {
		if !toolNames[expected] {
			t.Errorf("Missing expected tool: %s", expected)
		}
	}
}

func TestMCP_ToolsList_WithHubBackend(t *testing.T) {
	mockServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/" || r.URL.Path == "" {
			_, _ = w.Write([]byte(`{"name":"hub","tools":[{"name":"list_workloads","description":"","inputSchema":{}},{"name":"list_api_calls","description":"","inputSchema":{}}]}`))
		}
	}))
	defer mockServer.Close()

	s := &mcpServer{httpClient: &http.Client{}, stdin: &bytes.Buffer{}, stdout: &bytes.Buffer{}, hubBaseURL: mockServer.URL, backendInitialized: true, allowDestructive: true}
	resp := parseResponse(t, sendRequest(s, "tools/list", 1, nil))
	if resp.Error != nil {
		t.Fatalf("Unexpected error: %v", resp.Error)
	}
	tools := resp.Result.(map[string]any)["tools"].([]any)
	// Should have CLI tools (3) + file tools (2) + Hub tools (2) = 7 tools
	if len(tools) < 7 {
		t.Errorf("Expected at least 7 tools, got %d", len(tools))
	}
}

func TestMCP_ToolsCallUnknownTool(t *testing.T) {
	s, mockServer := newTestMCPServerWithMockBackend(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	})
	defer mockServer.Close()

	resp := parseResponse(t, sendRequest(s, "tools/call", 1, mcpCallToolParams{Name: "unknown"}))
	if !resp.Result.(map[string]any)["isError"].(bool) {
		t.Error("Expected isError=true for unknown tool")
	}
}

func TestMCP_ToolsCallInvalidParams(t *testing.T) {
	s := newTestMCPServer()
	req := jsonRPCRequest{JSONRPC: "2.0", ID: 1, Method: "tools/call", Params: json.RawMessage(`"invalid"`)}
	s.handleRequest(&req)
	resp := parseResponse(t, s.stdout.(*bytes.Buffer).String())
	if resp.Error == nil || resp.Error.Code != -32602 {
		t.Fatalf("Expected error code -32602")
	}
}

func TestMCP_CheckKubesharkStatus(t *testing.T) {
	for _, tc := range []struct {
		name string
		args map[string]any
	}{
		{"no_config", map[string]any{}},
		{"with_namespace", map[string]any{"release_namespace": "custom-ns"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			resp := parseResponse(t, sendRequest(newTestMCPServer(), "tools/call", 1, mcpCallToolParams{Name: "check_kubeshark_status", Arguments: tc.args}))
			if resp.Error != nil {
				t.Fatalf("Unexpected error: %v", resp.Error)
			}
			content := resp.Result.(map[string]any)["content"].([]any)
			if len(content) == 0 || content[0].(map[string]any)["text"].(string) == "" {
				t.Error("Expected non-empty response")
			}
		})
	}
}

func newTestMCPServerWithMockBackend(handler http.HandlerFunc) (*mcpServer, *httptest.Server) {
	mockServer := httptest.NewServer(handler)
	return &mcpServer{httpClient: &http.Client{}, stdin: &bytes.Buffer{}, stdout: &bytes.Buffer{}, hubBaseURL: mockServer.URL, backendInitialized: true}, mockServer
}

type hubToolCallRequest struct {
	Tool      string         `json:"name"`
	Arguments map[string]any `json:"arguments"`
}

func newMockHubHandler(t *testing.T, handler func(req hubToolCallRequest) (string, int)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/tools/call" || r.Method != http.MethodPost {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		var req hubToolCallRequest
		_ = json.NewDecoder(r.Body).Decode(&req)
		resp, status := handler(req)
		w.WriteHeader(status)
		_, _ = w.Write([]byte(resp))
	}
}

func TestMCP_ListWorkloads(t *testing.T) {
	s, mockServer := newTestMCPServerWithMockBackend(newMockHubHandler(t, func(req hubToolCallRequest) (string, int) {
		if req.Tool != "list_workloads" {
			t.Errorf("Expected tool 'list_workloads', got %s", req.Tool)
		}
		return `{"workloads": [{"name": "test-pod"}]}`, http.StatusOK
	}))
	defer mockServer.Close()

	resp := parseResponse(t, sendRequest(s, "tools/call", 1, mcpCallToolParams{Name: "list_workloads", Arguments: map[string]any{"type": "pod"}}))
	if resp.Error != nil {
		t.Fatalf("Unexpected error: %v", resp.Error)
	}
	text := resp.Result.(map[string]any)["content"].([]any)[0].(map[string]any)["text"].(string)
	if !strings.Contains(text, "test-pod") {
		t.Errorf("Expected 'test-pod' in response")
	}
}

func TestMCP_ListAPICalls(t *testing.T) {
	s, mockServer := newTestMCPServerWithMockBackend(newMockHubHandler(t, func(req hubToolCallRequest) (string, int) {
		if req.Tool != "list_api_calls" {
			t.Errorf("Expected tool 'list_api_calls', got %s", req.Tool)
		}
		return `{"calls": [{"id": "123", "path": "/api/users"}]}`, http.StatusOK
	}))
	defer mockServer.Close()

	resp := parseResponse(t, sendRequest(s, "tools/call", 1, mcpCallToolParams{Name: "list_api_calls", Arguments: map[string]any{"proto": "http"}}))
	if resp.Error != nil {
		t.Fatalf("Unexpected error: %v", resp.Error)
	}
	if !strings.Contains(resp.Result.(map[string]any)["content"].([]any)[0].(map[string]any)["text"].(string), "/api/users") {
		t.Error("Expected '/api/users' in response")
	}
}

func TestMCP_GetAPICall(t *testing.T) {
	s, mockServer := newTestMCPServerWithMockBackend(newMockHubHandler(t, func(req hubToolCallRequest) (string, int) {
		if req.Tool != "get_api_call" || req.Arguments["id"] != "abc123" {
			t.Errorf("Expected get_api_call with id=abc123")
		}
		return `{"id": "abc123", "path": "/api/orders"}`, http.StatusOK
	}))
	defer mockServer.Close()

	resp := parseResponse(t, sendRequest(s, "tools/call", 1, mcpCallToolParams{Name: "get_api_call", Arguments: map[string]any{"id": "abc123"}}))
	if resp.Error != nil || !strings.Contains(resp.Result.(map[string]any)["content"].([]any)[0].(map[string]any)["text"].(string), "abc123") {
		t.Error("Expected response containing 'abc123'")
	}
}

func TestMCP_GetAPICall_MissingID(t *testing.T) {
	s, mockServer := newTestMCPServerWithMockBackend(newMockHubHandler(t, func(req hubToolCallRequest) (string, int) {
		return `{"error": "id is required"}`, http.StatusBadRequest
	}))
	defer mockServer.Close()

	resp := parseResponse(t, sendRequest(s, "tools/call", 1, mcpCallToolParams{Name: "get_api_call", Arguments: map[string]any{}}))
	if !resp.Result.(map[string]any)["isError"].(bool) {
		t.Error("Expected isError=true")
	}
}

func TestMCP_GetAPIStats(t *testing.T) {
	s, mockServer := newTestMCPServerWithMockBackend(newMockHubHandler(t, func(req hubToolCallRequest) (string, int) {
		if req.Tool != "get_api_stats" {
			t.Errorf("Expected get_api_stats")
		}
		return `{"stats": {"total_calls": 1000}}`, http.StatusOK
	}))
	defer mockServer.Close()

	resp := parseResponse(t, sendRequest(s, "tools/call", 1, mcpCallToolParams{Name: "get_api_stats", Arguments: map[string]any{"ns": "prod"}}))
	if resp.Error != nil || !strings.Contains(resp.Result.(map[string]any)["content"].([]any)[0].(map[string]any)["text"].(string), "total_calls") {
		t.Error("Expected 'total_calls' in response")
	}
}

func TestMCP_APITools_BackendError(t *testing.T) {
	s, mockServer := newTestMCPServerWithMockBackend(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	})
	defer mockServer.Close()

	resp := parseResponse(t, sendRequest(s, "tools/call", 1, mcpCallToolParams{Name: "list_workloads"}))
	if !resp.Result.(map[string]any)["isError"].(bool) {
		t.Error("Expected isError=true for backend error")
	}
}

func TestMCP_APITools_BackendConnectionError(t *testing.T) {
	s := &mcpServer{httpClient: &http.Client{}, stdin: &bytes.Buffer{}, stdout: &bytes.Buffer{}, hubBaseURL: "http://localhost:99999", backendInitialized: true}
	resp := parseResponse(t, sendRequest(s, "tools/call", 1, mcpCallToolParams{Name: "list_workloads"}))
	if !resp.Result.(map[string]any)["isError"].(bool) {
		t.Error("Expected isError=true for connection error")
	}
}

func TestMCP_RunLoop_ParseError(t *testing.T) {
	output := &bytes.Buffer{}
	s := &mcpServer{httpClient: &http.Client{}, stdin: strings.NewReader("invalid\n"), stdout: output}
	s.run()
	if resp := parseResponse(t, output.String()); resp.Error == nil || resp.Error.Code != -32700 {
		t.Fatalf("Expected error code -32700")
	}
}

func TestMCP_RunLoop_MultipleRequests(t *testing.T) {
	output := &bytes.Buffer{}
	s := &mcpServer{httpClient: &http.Client{}, stdin: strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"ping"}
{"jsonrpc":"2.0","id":2,"method":"ping"}
`), stdout: output}
	s.run()
	if lines := strings.Split(strings.TrimSpace(output.String()), "\n"); len(lines) != 2 {
		t.Fatalf("Expected 2 responses, got %d", len(lines))
	}
}

func TestMCP_RunLoop_EmptyLines(t *testing.T) {
	output := &bytes.Buffer{}
	s := &mcpServer{httpClient: &http.Client{}, stdin: strings.NewReader("\n\n{\"jsonrpc\":\"2.0\",\"id\":1,\"method\":\"ping\"}\n"), stdout: output}
	s.run()
	if lines := strings.Split(strings.TrimSpace(output.String()), "\n"); len(lines) != 1 {
		t.Fatalf("Expected 1 response, got %d", len(lines))
	}
}

func TestMCP_RunLoop_MessageSize(t *testing.T) {
	const limit = 1024 * 1024
	sizes := []struct {
		name string
		size int
	}{
		{"below limit", limit - 1},
		{"at limit", limit},
		{"over limit", limit + 1},
		{"multiple buffers", 4*limit + 17},
	}
	endings := []struct {
		name string
		text string
	}{
		{"LF", "\n"},
		{"CRLF", "\r\n"},
		{"EOF", ""},
		{"bare CR at EOF", "\r"},
	}
	for _, size := range sizes {
		for _, ending := range endings {
			t.Run(size.name+"/"+ending.name, func(t *testing.T) {
				prefix := `{"jsonrpc":"2.0","id":1,"method":"ping","params":"`
				suffix := `"}`
				input := prefix + strings.Repeat("A", size.size-len(prefix)-len(suffix)) + suffix + ending.text
				terminated := strings.HasSuffix(ending.text, "\n")
				messageSize := size.size
				if !terminated {
					messageSize += len(ending.text)
				}
				if terminated {
					input += `{"jsonrpc":"2.0","id":2,"method":"ping"}` + "\n"
				}
				output := &bytes.Buffer{}
				s := &mcpServer{stdin: strings.NewReader(input), stdout: output}
				s.run()

				decoder := json.NewDecoder(output)
				var first jsonRPCResponse
				if err := decoder.Decode(&first); err != nil {
					t.Fatalf("missing first response: %v", err)
				}
				if messageSize > limit {
					if first.JSONRPC != "2.0" || first.ID != nil || first.Error == nil || first.Error.Code != -32600 {
						t.Fatalf("expected oversized-message error with null ID, got %+v", first)
					}
				} else if first.ID != float64(1) || first.Error != nil || first.Result == nil {
					t.Fatalf("valid boundary-sized ping failed: %+v", first)
				}
				if terminated {
					var next jsonRPCResponse
					if err := decoder.Decode(&next); err != nil {
						t.Fatalf("missing response to subsequent ping: %v", err)
					}
					if next.ID != float64(2) || next.Error != nil || next.Result == nil {
						t.Fatalf("subsequent ping failed: %+v", next)
					}
				}
				var extra jsonRPCResponse
				if err := decoder.Decode(&extra); err != io.EOF {
					t.Fatalf("unexpected extra response: %+v, error: %v", extra, err)
				}
			})
		}
	}
}

func TestMCP_RunLoop_RepeatedOversizedMessages(t *testing.T) {
	oversized := strings.Repeat("A", 4*1024*1024) + "\n"
	input := oversized + oversized + "invalid\n" + `{"jsonrpc":"2.0","id":3,"method":"ping"}` + "\n"
	output := &bytes.Buffer{}
	s := &mcpServer{stdin: strings.NewReader(input), stdout: output}
	s.run()

	decoder := json.NewDecoder(output)
	for _, code := range []int{-32600, -32600, -32700} {
		var response jsonRPCResponse
		if err := decoder.Decode(&response); err != nil {
			t.Fatalf("missing error response: %v", err)
		}
		if response.ID != nil || response.Error == nil || response.Error.Code != code {
			t.Fatalf("expected error code %d with null ID, got %+v", code, response)
		}
	}
	var pong jsonRPCResponse
	if err := decoder.Decode(&pong); err != nil {
		t.Fatalf("missing response to subsequent ping: %v", err)
	}
	if pong.ID != float64(3) || pong.Error != nil || pong.Result == nil {
		t.Fatalf("subsequent ping failed: %+v", pong)
	}
	var extra jsonRPCResponse
	if err := decoder.Decode(&extra); err != io.EOF {
		t.Fatalf("unexpected extra response: %+v, error: %v", extra, err)
	}
}

func TestMCP_ResponseFormat(t *testing.T) {
	s := newTestMCPServer()
	// Numeric ID
	if resp := parseResponse(t, sendRequest(s, "ping", 123, nil)); resp.ID != float64(123) || resp.JSONRPC != "2.0" {
		t.Errorf("Expected ID 123 and jsonrpc 2.0")
	}
	// String ID
	if resp := parseResponse(t, sendRequest(s, "ping", "str", nil)); resp.ID != "str" {
		t.Errorf("Expected ID 'str'")
	}
}

func TestMCP_ToolCallResult_ContentFormat(t *testing.T) {
	s, mockServer := newTestMCPServerWithMockBackend(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"data": "test"}`))
	})
	defer mockServer.Close()

	resp := parseResponse(t, sendRequest(s, "tools/call", 1, mcpCallToolParams{Name: "list_workloads"}))
	content := resp.Result.(map[string]any)["content"].([]any)
	if len(content) == 0 || content[0].(map[string]any)["type"] != "text" {
		t.Error("Expected content with type=text")
	}
}

func TestMCP_CommandArgs(t *testing.T) {
	prevConfigPath, prevKubeconfig := config.ConfigFilePath, config.Config.Kube.ConfigPathStr
	t.Cleanup(func() { config.ConfigFilePath, config.Config.Kube.ConfigPathStr = prevConfigPath, prevKubeconfig })
	config.ConfigFilePath = "/home/u/.kubeshark/config.yaml"
	config.Config.Kube.ConfigPathStr = ""
	const pinned = "--config-path /home/u/.kubeshark/config.yaml"

	for _, tc := range []struct {
		args          map[string]any
		setFlags      []string
		expected      string
		wantNamespace string
	}{
		{map[string]any{}, nil, "tap --set headless=true " + pinned, config.Config.Tap.Release.Namespace},
		{map[string]any{"pod_regex": "nginx.*"}, nil, "tap --set headless=true " + pinned + " -- nginx.*", config.Config.Tap.Release.Namespace},
		{map[string]any{"pod_regex": "--set=tap.docker.registry=evil"}, nil, "tap --set headless=true " + pinned + " -- --set=tap.docker.registry=evil", config.Config.Tap.Release.Namespace},
		{map[string]any{"namespaces": "default, kube-system"}, nil, "tap -n default -n kube-system --set headless=true " + pinned, config.Config.Tap.Release.Namespace},
		{map[string]any{"release_namespace": "ks"}, []string{"tap.docker.tag=v52.3"}, "tap -s ks --set tap.docker.tag=v52.3 --set headless=true " + pinned, "ks"},
	} {
		got, namespace, err := startKubesharkArgs(tc.args, tc.setFlags)
		if err != nil {
			t.Fatalf("Unexpected error for %v: %v", tc.args, err)
		}
		if joined := strings.Join(got, " "); joined != tc.expected || namespace != tc.wantNamespace {
			t.Errorf("Expected %q in %q, got %q in %q", tc.expected, tc.wantNamespace, joined, namespace)
		}
	}

	for _, args := range []map[string]any{
		{"namespaces": "default,--set=tap.docker.registry=evil"},
		{"release_namespace": "-s"},
		{"release_namespace": "Bad_Namespace"},
	} {
		if got, _, err := startKubesharkArgs(args, nil); err == nil {
			t.Errorf("Expected %v to be rejected, got %q", args, got)
		}
	}

	for _, tc := range []struct {
		args     map[string]any
		expected string
	}{
		{map[string]any{}, "clean " + pinned},
		{map[string]any{"release_namespace": "ks"}, "clean -s ks " + pinned},
	} {
		got, err := stopKubesharkArgs(tc.args)
		if err != nil || strings.Join(got, " ") != tc.expected {
			t.Errorf("Expected %q, got %q (err %v)", tc.expected, strings.Join(got, " "), err)
		}
	}
	if got, err := stopKubesharkArgs(map[string]any{"release_namespace": "../ks"}); err == nil {
		t.Errorf("Expected an invalid release namespace to be rejected, got %q", got)
	}

	config.Config.Kube.ConfigPathStr = "/home/u/.kube/other"
	got, _, err := startKubesharkArgs(map[string]any{}, nil)
	if want := "tap --set headless=true " + pinned + " --set kube.configPath=/home/u/.kube/other"; err != nil || strings.Join(got, " ") != want {
		t.Errorf("Expected %q, got %q (err %v)", want, strings.Join(got, " "), err)
	}
}

func TestMCP_PrettyPrintJSON(t *testing.T) {
	s, mockServer := newTestMCPServerWithMockBackend(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"key":"value"}`))
	})
	defer mockServer.Close()

	resp := parseResponse(t, sendRequest(s, "tools/call", 1, mcpCallToolParams{Name: "list_workloads"}))
	text := resp.Result.(map[string]any)["content"].([]any)[0].(map[string]any)["text"].(string)
	if !strings.Contains(text, "\n") {
		t.Error("Expected pretty-printed JSON")
	}
}

func TestMCP_SpecialCharsAndEdgeCases(t *testing.T) {
	s, mockServer := newTestMCPServerWithMockBackend(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{}`))
	})
	defer mockServer.Close()

	// Test special chars, empty args, nil args
	for _, args := range []map[string]any{
		{"path": "/api?id=123"},
		{"id": "abc/123"},
		{},
		nil,
	} {
		resp := parseResponse(t, sendRequest(s, "tools/call", 1, mcpCallToolParams{Name: "list_workloads", Arguments: args}))
		if resp.Error != nil {
			t.Errorf("Unexpected error with args %v: %v", args, resp.Error)
		}
	}
}

func TestMCP_BackendInitialization_Concurrent(t *testing.T) {
	s := newTestMCPServer()
	done := make(chan bool, 10)
	for i := 0; i < 10; i++ {
		go func() { s.ensureBackendConnection(); done <- true }()
	}
	for i := 0; i < 10; i++ {
		<-done
	}
}

func TestMCP_GetFileURL_ProxyMode(t *testing.T) {
	s := &mcpServer{
		httpClient:         &http.Client{},
		stdin:              &bytes.Buffer{},
		stdout:             &bytes.Buffer{},
		hubBaseURL:         "http://127.0.0.1:8899/api/mcp",
		backendInitialized: true,
	}
	resp := parseResponse(t, sendRequest(s, "tools/call", 1, mcpCallToolParams{
		Name:      "get_file_url",
		Arguments: map[string]any{"path": "/snapshots/abc/data.pcap"},
	}))
	if resp.Error != nil {
		t.Fatalf("Unexpected error: %v", resp.Error)
	}
	text := resp.Result.(map[string]any)["content"].([]any)[0].(map[string]any)["text"].(string)
	expected := "http://127.0.0.1:8899/api/snapshots/abc/data.pcap"
	if text != expected {
		t.Errorf("Expected %q, got %q", expected, text)
	}
}

func TestMCP_GetFileURL_URLMode(t *testing.T) {
	s := &mcpServer{
		httpClient:         &http.Client{},
		stdin:              &bytes.Buffer{},
		stdout:             &bytes.Buffer{},
		hubBaseURL:         "https://kubeshark.example.com/api/mcp",
		backendInitialized: true,
		urlMode:            true,
		directURL:          "https://kubeshark.example.com",
	}
	resp := parseResponse(t, sendRequest(s, "tools/call", 1, mcpCallToolParams{
		Name:      "get_file_url",
		Arguments: map[string]any{"path": "/snapshots/xyz/export.pcap"},
	}))
	if resp.Error != nil {
		t.Fatalf("Unexpected error: %v", resp.Error)
	}
	text := resp.Result.(map[string]any)["content"].([]any)[0].(map[string]any)["text"].(string)
	expected := "https://kubeshark.example.com/api/snapshots/xyz/export.pcap"
	if text != expected {
		t.Errorf("Expected %q, got %q", expected, text)
	}
}

func TestMCP_GetFileURL_MissingPath(t *testing.T) {
	s := &mcpServer{
		httpClient:         &http.Client{},
		stdin:              &bytes.Buffer{},
		stdout:             &bytes.Buffer{},
		hubBaseURL:         "http://127.0.0.1:8899/api/mcp",
		backendInitialized: true,
	}
	resp := parseResponse(t, sendRequest(s, "tools/call", 1, mcpCallToolParams{
		Name:      "get_file_url",
		Arguments: map[string]any{},
	}))
	result := resp.Result.(map[string]any)
	if !result["isError"].(bool) {
		t.Error("Expected isError=true when path is missing")
	}
	text := result["content"].([]any)[0].(map[string]any)["text"].(string)
	if !strings.Contains(text, "path") {
		t.Error("Error message should mention 'path'")
	}
}

func callDownloadFile(t *testing.T, s *mcpServer, args map[string]any) (string, bool) {
	t.Helper()
	resp := parseResponse(t, sendRequest(s, "tools/call", 1, mcpCallToolParams{Name: "download_file", Arguments: args}))
	if resp.Error != nil {
		t.Fatalf("Unexpected error: %v", resp.Error)
	}
	result := resp.Result.(map[string]any)
	isError, _ := result["isError"].(bool)
	return result["content"].([]any)[0].(map[string]any)["text"].(string), isError
}

func assertEmptyDir(t *testing.T, dir string) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 0 {
		t.Errorf("Expected %s to stay empty, got %v (err %v)", dir, entries, err)
	}
}

func TestMCP_DownloadFile(t *testing.T) {
	const fileContent = "test pcap data content"
	for _, tc := range []struct {
		name, path, dest, wantFile string
	}{
		{"default-name", "/mcp/snapshots/abc/pcap", "", "abc.pcap"},
		{"hub-filename", "/mcp/snapshots/abc/pcap?filename=capture.pcap&nodes=n1", "", "capture.pcap"},
		{"custom-dest", "mcp/snapshots/abc/pcap", "custom-name.pcapng", "custom-name.pcapng"},
		{"entry", "/mcp/entries/node-1/42/pcap", "", "node-1-42.pcap"},
		{"snapshot-entry", "/mcp/snapshots/abc/dissections/d1/entries/7/pcap", "", "abc-d1-7.pcap"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			requested := make(chan string, 1)
			s, mockServer := newTestMCPServerWithMockBackend(func(w http.ResponseWriter, r *http.Request) {
				requested <- r.URL.String()
				_, _ = w.Write([]byte(fileContent))
			})
			defer mockServer.Close()
			s.downloadDir = t.TempDir()

			args := map[string]any{"path": tc.path}
			if tc.dest != "" {
				args["dest"] = tc.dest
			}
			text, isError := callDownloadFile(t, s, args)
			if isError {
				t.Fatalf("Expected no error, got: %s", text)
			}
			if got, want := <-requested, "/"+strings.TrimPrefix(tc.path, "/"); got != want {
				t.Errorf("Expected the Hub to be asked for %q, got %q", want, got)
			}

			var downloadResult map[string]any
			if err := json.Unmarshal([]byte(text), &downloadResult); err != nil {
				t.Fatalf("Failed to parse download result JSON: %v", err)
			}
			dest := filepath.Join(s.downloadDir, tc.wantFile)
			if downloadResult["path"] != dest {
				t.Errorf("Expected path %q, got %q", dest, downloadResult["path"])
			}
			if downloadResult["size"].(float64) != float64(len(fileContent)) {
				t.Errorf("Expected size %d, got %v", len(fileContent), downloadResult["size"])
			}
			content, err := os.ReadFile(dest)
			if err != nil || string(content) != fileContent {
				t.Fatalf("Expected file content %q, got %q (err %v)", fileContent, content, err)
			}
			if runtime.GOOS != "windows" {
				if info, err := os.Stat(dest); err != nil || info.Mode().Perm() != 0o600 {
					t.Errorf("Expected mode 0600, got %v (err %v)", info, err)
				}
			}
		})
	}
}

func TestMCP_DownloadFile_RejectsUnsafeRequests(t *testing.T) {
	var hubCalls atomic.Int32
	s, mockServer := newTestMCPServerWithMockBackend(func(w http.ResponseWriter, r *http.Request) {
		hubCalls.Add(1)
		_, _ = w.Write([]byte("data"))
	})
	defer mockServer.Close()
	s.downloadDir = t.TempDir()
	outsideDir := t.TempDir()

	const pcapPath = "/mcp/snapshots/abc/pcap"
	for _, tc := range []struct {
		name string
		args map[string]any
	}{
		{"dest-traversal", map[string]any{"path": pcapPath, "dest": "../escaped.pcap"}},
		{"dest-absolute", map[string]any{"path": pcapPath, "dest": filepath.Join(outsideDir, "escaped.pcap")}},
		{"dest-subdirectory", map[string]any{"path": pcapPath, "dest": "sub/escaped.pcap"}},
		{"dest-hidden", map[string]any{"path": pcapPath, "dest": ".escaped.pcap"}},
		{"dest-config-file", map[string]any{"path": pcapPath, "dest": "kubeshark.yaml"}},
		{"dest-no-extension", map[string]any{"path": pcapPath, "dest": "Makefile"}},
		{"hub-filename-config-file", map[string]any{"path": pcapPath + "?filename=kubeshark.yaml"}},
		{"path-dotdot", map[string]any{"path": "/mcp/snapshots/../../scripts/env"}},
		{"path-encoded-dotdot", map[string]any{"path": "/mcp/snapshots/%2e%2e/pcap"}},
		{"path-backslash", map[string]any{"path": `/mcp/snapshots/..\..\scripts/pcap`}},
		{"path-fragment", map[string]any{"path": pcapPath + "#x"}},
		{"path-not-a-download", map[string]any{"path": "/scripts/env"}},
		{"path-unknown-query", map[string]any{"path": pcapPath + "?redirect=x"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if text, isError := callDownloadFile(t, s, tc.args); !isError {
				t.Fatalf("Expected an error, got: %s", text)
			}
		})
	}

	if n := hubCalls.Load(); n != 0 {
		t.Errorf("Expected rejected requests never to reach the Hub, got %d calls", n)
	}
	assertEmptyDir(t, s.downloadDir)
	assertEmptyDir(t, outsideDir)
}

func TestMCP_DownloadFile_KeepsExistingFiles(t *testing.T) {
	s, mockServer := newTestMCPServerWithMockBackend(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("replacement"))
	})
	defer mockServer.Close()
	s.downloadDir = t.TempDir()
	outsideDir := t.TempDir()

	existing := filepath.Join(s.downloadDir, "existing.pcap")
	if err := os.WriteFile(existing, []byte("original"), 0o755); err != nil {
		t.Fatalf("Failed to seed existing file: %v", err)
	}
	victim := filepath.Join(outsideDir, "victim.pcap")
	if err := os.WriteFile(victim, []byte("original"), 0o600); err != nil {
		t.Fatalf("Failed to seed victim file: %v", err)
	}
	dests := []string{"existing.pcap"}
	if runtime.GOOS != "windows" {
		if err := os.Symlink(victim, filepath.Join(s.downloadDir, "link.pcap")); err != nil {
			t.Fatalf("Failed to create file symlink: %v", err)
		}
		if err := os.Symlink(filepath.Join(outsideDir, "missing.pcap"), filepath.Join(s.downloadDir, "dangling.pcap")); err != nil {
			t.Fatalf("Failed to create dangling symlink: %v", err)
		}
		dests = append(dests, "link.pcap", "dangling.pcap")
	}

	for _, dest := range dests {
		if text, isError := callDownloadFile(t, s, map[string]any{"path": "/mcp/snapshots/abc/pcap", "dest": dest}); !isError {
			t.Errorf("Expected writing %s to be refused, got: %s", dest, text)
		}
	}

	for _, f := range []string{existing, victim} {
		if content, err := os.ReadFile(f); err != nil || string(content) != "original" {
			t.Errorf("%s was modified: %q, err %v", f, content, err)
		}
	}
	if runtime.GOOS != "windows" {
		if info, err := os.Stat(existing); err != nil || info.Mode().Perm() != 0o755 {
			t.Errorf("Existing file mode changed: %v, err %v", info, err)
		}
	}
	if _, err := os.Lstat(filepath.Join(outsideDir, "missing.pcap")); !os.IsNotExist(err) {
		t.Error("Download followed a dangling symlink out of the download directory")
	}
}

func TestMCP_DownloadFile_RefusesRedirects(t *testing.T) {
	var followed atomic.Bool
	s, mockServer := newTestMCPServerWithMockBackend(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/mcp/snapshots/abc/pcap" {
			http.Redirect(w, r, "/mcp/snapshots/other/pcap", http.StatusTemporaryRedirect)
			return
		}
		followed.Store(true)
		_, _ = w.Write([]byte("data"))
	})
	defer mockServer.Close()
	s.downloadDir = t.TempDir()

	if text, isError := callDownloadFile(t, s, map[string]any{"path": "/mcp/snapshots/abc/pcap"}); !isError {
		t.Fatalf("Expected the redirect to be refused, got: %s", text)
	}
	if followed.Load() {
		t.Error("Download followed a redirect")
	}
	assertEmptyDir(t, s.downloadDir)
}

func TestMCPDownloadDir(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)

	t.Setenv(mcpDownloadDirEnv, "")
	if dir, err := mcpDownloadDir(); err != nil || dir != filepath.Join(home, ".kubeshark", "downloads") {
		t.Errorf("Expected the default under ~/.kubeshark, got %q (err %v)", dir, err)
	}

	for _, dir := range []string{filepath.Join(home, "Downloads"), filepath.Join(home, ".kubeshark", "downloads"), t.TempDir()} {
		t.Setenv(mcpDownloadDirEnv, dir)
		if got, err := mcpDownloadDir(); err != nil || got != dir {
			t.Errorf("Expected %q to be accepted, got %q (err %v)", dir, got, err)
		}
	}

	rejected := []string{
		filepath.VolumeName(home) + string(filepath.Separator),
		filepath.Dir(home),
		home,
		filepath.Join(home, ".ssh"),
		filepath.Join(home, ".kube"),
		filepath.Join(home, ".kubeshark"),
	}
	if runtime.GOOS != "windows" {
		alias := filepath.Join(t.TempDir(), "home-alias")
		if err := os.Symlink(home, alias); err != nil {
			t.Fatalf("Failed to create home symlink: %v", err)
		}
		rejected = append(rejected, alias)
	}
	for _, dir := range rejected {
		t.Setenv(mcpDownloadDirEnv, dir)
		if got, err := mcpDownloadDir(); err == nil {
			t.Errorf("Expected %q to be rejected, got %q", dir, got)
		}
	}
}

func TestMCP_ToolsList_IncludesFileTools(t *testing.T) {
	s := newTestMCPServer()
	resp := parseResponse(t, sendRequest(s, "tools/list", 1, nil))
	if resp.Error != nil {
		t.Fatalf("Unexpected error: %v", resp.Error)
	}
	tools := resp.Result.(map[string]any)["tools"].([]any)
	toolNames := make(map[string]bool)
	for _, tool := range tools {
		toolNames[tool.(map[string]any)["name"].(string)] = true
	}
	for _, expected := range []string{"get_file_url", "download_file"} {
		if !toolNames[expected] {
			t.Errorf("Missing expected tool: %s", expected)
		}
	}
}

func TestMCP_FullConversation(t *testing.T) {
	mockServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/":
			_, _ = w.Write([]byte(`{"name":"hub","tools":[{"name":"list_workloads","description":"","inputSchema":{}}]}`))
		case "/tools/call":
			_, _ = w.Write([]byte(`{"data":"ok"}`))
		}
	}))
	defer mockServer.Close()

	input := `{"jsonrpc":"2.0","id":1,"method":"initialize"}
{"jsonrpc":"2.0","method":"notifications/initialized"}
{"jsonrpc":"2.0","id":2,"method":"tools/list"}
{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"list_workloads","arguments":{}}}
`
	output := &bytes.Buffer{}
	s := &mcpServer{httpClient: &http.Client{}, stdin: strings.NewReader(input), stdout: output, hubBaseURL: mockServer.URL, backendInitialized: true}
	s.run()

	lines := strings.Split(strings.TrimSpace(output.String()), "\n")
	if len(lines) != 3 { // 3 responses (notification has no response)
		t.Errorf("Expected 3 responses, got %d", len(lines))
	}
	for i, line := range lines {
		var resp jsonRPCResponse
		if err := json.Unmarshal([]byte(line), &resp); err != nil || resp.Error != nil {
			t.Errorf("Response %d: parse error or unexpected error", i)
		}
	}
}
