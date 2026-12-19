package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"time"

	"browser-copilot-backend/internal/db"
	"github.com/tmc/langchaingo/tools"
)

const (
	actionTimeout   = 30 * time.Second
	approvalTimeout = 90 * time.Second
)

// ApprovalRequest is sent to the browser sidebar before mutating actions execute.
type ApprovalRequest struct {
	Type      string `json:"type"`
	RequestID string `json:"request_id"`
	Action    string `json:"action"`
	Target    string `json:"target,omitempty"`
	Value     string `json:"value,omitempty"`
}

// ApprovalResponse is received from the browser sidebar.
type ApprovalResponse struct {
	Type      string `json:"type"`
	RequestID string `json:"request_id"`
	Approved  bool   `json:"approved"`
}

// ActionRequest is sent to the browser
type ActionRequest struct {
	RequestID string `json:"request_id"`
	Action    string `json:"action"`
	Target    string `json:"target,omitempty"`
	Value     string `json:"value,omitempty"`
}

// ActionResponse is received from the browser
type ActionResponse struct {
	RequestID string `json:"request_id"`
	Result    string `json:"result"`
	Error     string `json:"error,omitempty"`
}

// SessionManager manages active WebSocket connections, approvals, and pending tool actions
type SessionManager struct {
	mu               sync.Mutex
	PendingActions   map[string]chan string
	PendingApprovals map[string]chan bool
	RequestOwners    map[string]string
	RequireApproval  bool
	SendToBrowser    func(sessionID string, msg []byte) error
}

var GlobalSessionManager = &SessionManager{
	PendingActions:   make(map[string]chan string),
	PendingApprovals: make(map[string]chan bool),
	RequestOwners:    make(map[string]string),
	RequireApproval:  true,
}

// RequiresApproval returns true for browser actions that mutate page state or navigate.
func RequiresApproval(action string) bool {
	switch action {
	case "click", "fill_input", "navigate", "browser_history":
		return true
	default:
		return false
	}
}

func logBrowserAction(sessionID, action, target, value, status string) {
	if db.PG == nil {
		return
	}
	payload, _ := json.Marshal(map[string]string{"target": target, "value": value})
	_, _ = db.PG.Exec(
		`INSERT INTO browser_actions (session_id, action_type, payload, status) VALUES ($1, $2, $3, $4)`,
		sessionID, action, string(payload), status,
	)
}

func (s *SessionManager) RequestApproval(sessionID, action, target, value string) (bool, error) {
	return s.RequestApprovalCtx(context.Background(), sessionID, action, target, value)
}

func (s *SessionManager) RequestApprovalCtx(ctx context.Context, sessionID, action, target, value string) (bool, error) {
	if s.SendToBrowser == nil {
		return false, fmt.Errorf("no browser connection available")
	}

	requestID := fmt.Sprintf("appr-%d", time.Now().UnixNano())
	ch := make(chan bool, 1)

	s.mu.Lock()
	if s.PendingApprovals == nil {
		s.PendingApprovals = make(map[string]chan bool)
	}
	if s.RequestOwners == nil {
		s.RequestOwners = make(map[string]string)
	}
	s.PendingApprovals[requestID] = ch
	s.RequestOwners[requestID] = sessionID
	s.mu.Unlock()

	msg, _ := json.Marshal(ApprovalRequest{
		Type:      "approval_request",
		RequestID: requestID,
		Action:    action,
		Target:    target,
		Value:     value,
	})

	if err := s.SendToBrowser(sessionID, msg); err != nil {
		s.mu.Lock()
		delete(s.PendingApprovals, requestID)
		delete(s.RequestOwners, requestID)
		s.mu.Unlock()
		return false, err
	}

	timer := time.NewTimer(approvalTimeout)
	defer timer.Stop()

	select {
	case approved := <-ch:
		return approved, nil
	case <-ctx.Done():
		s.mu.Lock()
		delete(s.PendingApprovals, requestID)
		delete(s.RequestOwners, requestID)
		s.mu.Unlock()
		return false, ctx.Err()
	case <-timer.C:
		s.mu.Lock()
		delete(s.PendingApprovals, requestID)
		delete(s.RequestOwners, requestID)
		s.mu.Unlock()
		return false, fmt.Errorf("timeout waiting for user approval")
	}
}

func (s *SessionManager) ResolveApproval(sessionID, requestID string, approved bool) bool {
	s.mu.Lock()
	defer s.mu.Unlock()

	if owner, hasOwner := s.RequestOwners[requestID]; hasOwner && owner != sessionID {
		return false
	}
	if ch, ok := s.PendingApprovals[requestID]; ok {
		ch <- approved
		delete(s.PendingApprovals, requestID)
		delete(s.RequestOwners, requestID)
		return true
	}
	return false
}

func (s *SessionManager) DispatchAction(sessionID, action, target, value string) (string, error) {
	return s.DispatchActionCtx(context.Background(), sessionID, action, target, value)
}

func (s *SessionManager) DispatchActionCtx(ctx context.Context, sessionID, action, target, value string) (string, error) {
	if s.SendToBrowser == nil {
		return "", fmt.Errorf("no browser connection available")
	}

	if s.RequireApproval && RequiresApproval(action) {
		logBrowserAction(sessionID, action, target, value, "pending")
		approved, err := s.RequestApprovalCtx(ctx, sessionID, action, target, value)
		if err != nil {
			status := "timeout"
			if ctx.Err() != nil {
				status = "cancelled"
			}
			logBrowserAction(sessionID, action, target, value, status)
			return "", err
		}
		if !approved {
			logBrowserAction(sessionID, action, target, value, "rejected")
			return "Action rejected by user", nil
		}
		logBrowserAction(sessionID, action, target, value, "approved")
	}

	requestID := fmt.Sprintf("%d", time.Now().UnixNano())
	ch := make(chan string, 1)

	s.mu.Lock()
	if s.PendingActions == nil {
		s.PendingActions = make(map[string]chan string)
	}
	if s.RequestOwners == nil {
		s.RequestOwners = make(map[string]string)
	}
	s.PendingActions[requestID] = ch
	s.RequestOwners[requestID] = sessionID
	s.mu.Unlock()

	req := ActionRequest{
		RequestID: requestID,
		Action:    action,
		Target:    target,
		Value:     value,
	}

	msg, _ := json.Marshal(req)

	if err := s.SendToBrowser(sessionID, msg); err != nil {
		s.mu.Lock()
		delete(s.PendingActions, requestID)
		delete(s.RequestOwners, requestID)
		s.mu.Unlock()
		return "", err
	}

	// Wait for response, context cancellation, or timeout
	timer := time.NewTimer(actionTimeout)
	defer timer.Stop()

	select {
	case res := <-ch:
		logBrowserAction(sessionID, action, target, value, "executed")
		return res, nil
	case <-ctx.Done():
		s.mu.Lock()
		delete(s.PendingActions, requestID)
		delete(s.RequestOwners, requestID)
		s.mu.Unlock()
		return "", ctx.Err()
	case <-timer.C:
		s.mu.Lock()
		delete(s.PendingActions, requestID)
		delete(s.RequestOwners, requestID)
		s.mu.Unlock()
		return "", fmt.Errorf("timeout waiting for browser response")
	}
}

func (s *SessionManager) ResolveAction(sessionID, requestID, result string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()

	if owner, hasOwner := s.RequestOwners[requestID]; hasOwner && owner != sessionID {
		return false
	}
	if ch, ok := s.PendingActions[requestID]; ok {
		ch <- result
		delete(s.PendingActions, requestID)
		delete(s.RequestOwners, requestID)
		return true
	}
	return false
}

// BrowserTool is a generic tool that sends an action to the browser
type BrowserTool struct {
	NameDesc        string
	DescriptionDesc string
	SessionID       string
	ActionType      string
}

func (t *BrowserTool) Name() string        { return t.NameDesc }
func (t *BrowserTool) Description() string { return t.DescriptionDesc }
// normalizeToolInput unwraps {"__arg1": "..."} when a ReAct model echoes the OpenAI schema,
// while preserving raw string inputs.
func normalizeToolInput(input string) string {
	trimmed := strings.TrimSpace(input)
	if strings.HasPrefix(trimmed, "{") {
		var wrapper struct {
			Arg1 *string `json:"__arg1"`
		}
		if err := json.Unmarshal([]byte(trimmed), &wrapper); err == nil && wrapper.Arg1 != nil {
			return *wrapper.Arg1
		}
	}
	return input
}

func (t *BrowserTool) Call(ctx context.Context, input string) (string, error) {
	normalized := normalizeToolInput(input)
	if t.ActionType == "fill_input" && strings.Contains(normalized, "|") {
		parts := strings.SplitN(normalized, "|", 2)
		return GlobalSessionManager.DispatchActionCtx(ctx, t.SessionID, t.ActionType, strings.TrimSpace(parts[0]), parts[1])
	}
	return GlobalSessionManager.DispatchActionCtx(ctx, t.SessionID, t.ActionType, normalized, "")
}

// CreateBrowserTools returns a list of tools for the LangChain agent
func CreateBrowserTools(sessionID string) []tools.Tool {
	return []tools.Tool{
		&BrowserTool{
			NameDesc:        "navigate",
			DescriptionDesc: "Navigates to a specific URL. Pass {\"__arg1\": \"https://example.com\"}.",
			SessionID:       sessionID,
			ActionType:      "navigate",
		},
		&BrowserTool{
			NameDesc:        "extract_content",
			DescriptionDesc: "Reads all the text content of the current webpage. Always pass {\"__arg1\": \"body\"} as the argument.",
			SessionID:       sessionID,
			ActionType:      "extract_content",
		},
		&BrowserTool{
			NameDesc:        "extract_elements",
			DescriptionDesc: "Extracts all interactive elements from the current page and returns a list with stable IDs. Call this before clicking or filling inputs. Always pass {\"__arg1\": \"all\"} as the argument.",
			SessionID:       sessionID,
			ActionType:      "extract_elements",
		},
		&BrowserTool{
			NameDesc:        "click_element",
			DescriptionDesc: "Clicks an element on the page. Pass {\"__arg1\": \"<stable_id>\"} using an ID from extract_elements.",
			SessionID:       sessionID,
			ActionType:      "click",
		},
		&BrowserTool{
			NameDesc:        "fill_input",
			DescriptionDesc: "Fills a text input. Pass {\"__arg1\": \"123|hello\"} using <element_id>|<text_to_type>.",
			SessionID:       sessionID,
			ActionType:      "fill_input",
		},
		&BrowserTool{
			NameDesc:        "scroll",
			DescriptionDesc: "Scrolls the page. Pass {\"__arg1\": \"down\"} (one of: down, up, top, bottom).",
			SessionID:       sessionID,
			ActionType:      "scroll",
		},
		&BrowserTool{
			NameDesc:        "browser_history",
			DescriptionDesc: "Navigates browser history or refreshes the page. Pass {\"__arg1\": \"back\"} (one of: back, forward, refresh).",
			SessionID:       sessionID,
			ActionType:      "browser_history",
		},
		&BrowserTool{
			NameDesc:        "get_current_url",
			DescriptionDesc: "Returns the current URL of the active tab. Always pass {\"__arg1\": \"active\"} as the argument.",
			SessionID:       sessionID,
			ActionType:      "get_current_url",
		},
	}
}
