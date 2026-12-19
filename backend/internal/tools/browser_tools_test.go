package tools

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"testing"
	"time"
)

func TestCreateBrowserTools(t *testing.T) {
	toolList := CreateBrowserTools("session-1")
	if len(toolList) != 8 {
		t.Fatalf("expected 8 browser tools, got %d", len(toolList))
	}

	expected := map[string]bool{
		"navigate":         false,
		"extract_content":  false,
		"extract_elements": false,
		"click_element":    false,
		"fill_input":       false,
		"scroll":           false,
		"browser_history":  false,
		"get_current_url":  false,
	}

	for _, tool := range toolList {
		if _, ok := expected[tool.Name()]; !ok {
			t.Errorf("unexpected tool name: %s", tool.Name())
		}
		if tool.Description() == "" {
			t.Errorf("tool %s has empty description", tool.Name())
		}
		expected[tool.Name()] = true
	}

	for name, seen := range expected {
		if !seen {
			t.Errorf("missing expected tool: %s", name)
		}
	}
}

func TestSessionManager_DispatchAndResolve(t *testing.T) {
	sm := &SessionManager{
		PendingActions: make(map[string]chan string),
	}

	sm.SendToBrowser = func(sessionID string, msg []byte) error {
		if sessionID != "sess-123" {
			t.Errorf("expected sessionID sess-123, got %s", sessionID)
		}
		var req ActionRequest
		if err := json.Unmarshal(msg, &req); err != nil {
			return err
		}
		if req.Action != "click" || req.Target != "42" {
			t.Errorf("unexpected request payload: %+v", req)
		}
		go sm.ResolveAction("sess-123", req.RequestID, "clicked element 42")
		return nil
	}

	res, err := sm.DispatchAction("sess-123", "click", "42", "")
	if err != nil {
		t.Fatalf("DispatchAction returned unexpected error: %v", err)
	}
	if res != "clicked element 42" {
		t.Fatalf("expected 'clicked element 42', got %q", res)
	}

	sm.mu.Lock()
	remaining := len(sm.PendingActions)
	sm.mu.Unlock()
	if remaining != 0 {
		t.Fatalf("expected PendingActions to be cleaned up, found %d", remaining)
	}
}

func TestSessionManager_NoBrowserConnection(t *testing.T) {
	sm := &SessionManager{
		PendingActions: make(map[string]chan string),
	}

	_, err := sm.DispatchAction("sess-123", "navigate", "https://example.com", "")
	if err == nil {
		t.Fatal("expected error when SendToBrowser is nil")
	}
}

func TestSessionManager_SendErrorCleansUp(t *testing.T) {
	sm := &SessionManager{
		PendingActions: make(map[string]chan string),
		SendToBrowser: func(sessionID string, msg []byte) error {
			return errors.New("socket closed")
		},
	}

	_, err := sm.DispatchAction("sess-123", "scroll", "down", "")
	if err == nil {
		t.Fatal("expected error when SendToBrowser fails")
	}

	sm.mu.Lock()
	remaining := len(sm.PendingActions)
	sm.mu.Unlock()
	if remaining != 0 {
		t.Fatalf("expected PendingActions to be cleaned up on send error, found %d", remaining)
	}
}

func TestSessionManager_ConcurrentDispatches(t *testing.T) {
	sm := &SessionManager{
		PendingActions: make(map[string]chan string),
	}
	sm.SendToBrowser = func(sessionID string, msg []byte) error {
		var req ActionRequest
		if err := json.Unmarshal(msg, &req); err != nil {
			return err
		}
		go sm.ResolveAction("sess-concurrent", req.RequestID, "ok:"+req.Target)
		return nil
	}

	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			target := string(rune('a' + idx))
			res, err := sm.DispatchAction("sess-concurrent", "click", target, "")
			if err != nil {
				t.Errorf("concurrent dispatch %d failed: %v", idx, err)
				return
			}
			if res != "ok:"+target {
				t.Errorf("expected %q, got %q", "ok:"+target, res)
			}
		}(i)
	}
	wg.Wait()
}

func TestRequiresApproval(t *testing.T) {
	if !RequiresApproval("click") || !RequiresApproval("fill_input") || !RequiresApproval("navigate") || !RequiresApproval("browser_history") {
		t.Fatal("expected mutating actions to require approval")
	}
	if RequiresApproval("extract_content") || RequiresApproval("extract_elements") || RequiresApproval("get_current_url") || RequiresApproval("scroll") {
		t.Fatal("expected read-only/scroll actions not to require approval")
	}
}

func TestSessionManager_ApprovalApprovedAndRejected(t *testing.T) {
	// 1. Approved flow
	sm := &SessionManager{
		PendingActions:   make(map[string]chan string),
		PendingApprovals: make(map[string]chan bool),
		RequireApproval:  true,
	}
	sm.SendToBrowser = func(sessionID string, msg []byte) error {
		var appr ApprovalRequest
		if err := json.Unmarshal(msg, &appr); err == nil && appr.Type == "approval_request" {
			go sm.ResolveApproval("sess-1", appr.RequestID, true)
			return nil
		}
		var req ActionRequest
		if err := json.Unmarshal(msg, &req); err == nil && req.RequestID != "" {
			go sm.ResolveAction("sess-1", req.RequestID, "clicked after approval")
			return nil
		}
		return nil
	}

	res, err := sm.DispatchAction("sess-1", "click", "btn-1", "")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if res != "clicked after approval" {
		t.Fatalf("expected 'clicked after approval', got %q", res)
	}

	// 2. Rejected flow (action must NOT be dispatched to browser)
	actionDispatched := false
	sm2 := &SessionManager{
		PendingActions:   make(map[string]chan string),
		PendingApprovals: make(map[string]chan bool),
		RequireApproval:  true,
	}
	sm2.SendToBrowser = func(sessionID string, msg []byte) error {
		var appr ApprovalRequest
		if err := json.Unmarshal(msg, &appr); err == nil && appr.Type == "approval_request" {
			go sm2.ResolveApproval("sess-1", appr.RequestID, false)
			return nil
		}
		actionDispatched = true
		return nil
	}

	res, err = sm2.DispatchAction("sess-1", "click", "btn-1", "")
	if err != nil {
		t.Fatalf("unexpected error on rejection: %v", err)
	}
	if res != "Action rejected by user" {
		t.Fatalf("expected 'Action rejected by user', got %q", res)
	}
	if actionDispatched {
		t.Fatal("expected rejected action NOT to be dispatched to browser")
	}
}

func TestSessionManager_CrossSessionResolveRejected(t *testing.T) {
	sm := &SessionManager{
		PendingActions:   make(map[string]chan string),
		PendingApprovals: make(map[string]chan bool),
		RequestOwners:    make(map[string]string),
		RequireApproval:  true,
	}
	sm.SendToBrowser = func(_ string, msg []byte) error {
		var appr ApprovalRequest
		if err := json.Unmarshal(msg, &appr); err == nil && appr.Type == "approval_request" {
			// Attacker session tries to approve sess-victim's request
			if sm.ResolveApproval("sess-attacker", appr.RequestID, true) {
				t.Error("expected cross-session ResolveApproval to be rejected")
			}
			// Legitimate owner resolves it
			go sm.ResolveApproval("sess-victim", appr.RequestID, true)
			return nil
		}
		var req ActionRequest
		if err := json.Unmarshal(msg, &req); err == nil && req.RequestID != "" {
			if sm.ResolveAction("sess-attacker", req.RequestID, "spoofed") {
				t.Error("expected cross-session ResolveAction to be rejected")
			}
			go sm.ResolveAction("sess-victim", req.RequestID, "legit-ok")
			return nil
		}
		return nil
	}

	res, err := sm.DispatchAction("sess-victim", "click", "btn-1", "")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if res != "legit-ok" {
		t.Fatalf("expected 'legit-ok', got %q", res)
	}
}

func TestNormalizeToolInput(t *testing.T) {
	if got := normalizeToolInput(`{"__arg1": "https://example.com"}`); got != "https://example.com" {
		t.Fatalf("expected unwrapped URL, got %q", got)
	}
	if got := normalizeToolInput(`{"__arg1": "123|hello"}`); got != "123|hello" {
		t.Fatalf("expected unwrapped pipe input, got %q", got)
	}
	if got := normalizeToolInput(`https://raw.example.com`); got != "https://raw.example.com" {
		t.Fatalf("expected raw string preserved, got %q", got)
	}
}

func TestBrowserTool_CallWithArg1Wrapper(t *testing.T) {
	orig := GlobalSessionManager
	defer func() { GlobalSessionManager = orig }()

	sm := &SessionManager{
		PendingActions:   make(map[string]chan string),
		PendingApprovals: make(map[string]chan bool),
		RequireApproval:  false,
	}
	sm.SendToBrowser = func(_ string, msg []byte) error {
		var req ActionRequest
		if err := json.Unmarshal(msg, &req); err != nil {
			return err
		}
		if req.Action != "fill_input" || req.Target != "input-1" || req.Value != "hello" {
			t.Errorf("unexpected action payload: %+v", req)
		}
		go sm.ResolveAction("sess-wrap", req.RequestID, "filled")
		return nil
	}
	GlobalSessionManager = sm

	tool := &BrowserTool{
		NameDesc:   "fill_input",
		SessionID:  "sess-wrap",
		ActionType: "fill_input",
	}
	res, err := tool.Call(context.Background(), `{"__arg1": "input-1|hello"}`)
	if err != nil {
		t.Fatalf("Call returned error: %v", err)
	}
	if res != "filled" {
		t.Fatalf("expected 'filled', got %q", res)
	}
}

func TestSessionManager_ContextCancellation(t *testing.T) {
	// 1. Cancel while waiting for browser action response
	sm := &SessionManager{
		PendingActions:   make(map[string]chan string),
		PendingApprovals: make(map[string]chan bool),
		RequireApproval:  false,
		SendToBrowser:    func(_ string, _ []byte) error { return nil },
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()

	_, err := sm.DispatchActionCtx(ctx, "sess-cancel", "extract_content", "body", "")
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected DeadlineExceeded, got %v", err)
	}
	sm.mu.Lock()
	if len(sm.PendingActions) != 0 {
		sm.mu.Unlock()
		t.Fatalf("expected PendingActions cleanup on cancel, got %d", len(sm.PendingActions))
	}
	sm.mu.Unlock()

	// 2. Cancel while waiting for user approval
	smAppr := &SessionManager{
		PendingActions:   make(map[string]chan string),
		PendingApprovals: make(map[string]chan bool),
		RequireApproval:  true,
		SendToBrowser:    func(_ string, _ []byte) error { return nil },
	}
	ctx2, cancel2 := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel2()

	_, err = smAppr.DispatchActionCtx(ctx2, "sess-cancel", "click", "btn-1", "")
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected DeadlineExceeded on approval, got %v", err)
	}
	smAppr.mu.Lock()
	if len(smAppr.PendingApprovals) != 0 {
		smAppr.mu.Unlock()
		t.Fatalf("expected PendingApprovals cleanup on cancel, got %d", len(smAppr.PendingApprovals))
	}
	smAppr.mu.Unlock()
}
