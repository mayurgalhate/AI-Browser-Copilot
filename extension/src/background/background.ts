import { createSessionManager } from './session';
import { loadBackendConfig } from '../config/backendConfig';
import { BoundedIdSet } from './actionDedup';

// Tells TypeScript about the global 'chrome' variable
declare const chrome: any;

const sessionMgr = createSessionManager({
  get: (keys) => chrome.storage.local.get(keys),
  set: (items) => chrome.storage.local.set(items),
});

let ws: WebSocket | null = null;
let connectPromise: Promise<void> | null = null;
const sentApprovals = new BoundedIdSet(500);
const executedActions = new BoundedIdSet(500);

// Setup side panel behavior
chrome.sidePanel.setPanelBehavior({ openPanelOnActionClick: true }).catch(console.error);

async function getConfig() {
  return loadBackendConfig((keys) => chrome.storage.local.get(keys));
}

async function fetchWsTicket(apiBase: string, token: string, sessionID: string): Promise<string> {
  if (!token) return '';
  const resp = await fetch(`${apiBase}/auth/ws-ticket`, {
    method: 'POST',
    headers: {
      'Content-Type': 'application/json',
      Authorization: `Bearer ${token}`,
    },
    body: JSON.stringify({ session_id: sessionID }),
  });
  if (!resp.ok) {
    throw new Error(`WS ticket request failed: ${resp.status}`);
  }
  const data = await resp.json();
  return data.ticket || '';
}

function connectWebSocket(): Promise<void> {
  if (ws && (ws.readyState === WebSocket.OPEN || ws.readyState === WebSocket.CONNECTING)) {
    return Promise.resolve();
  }
  if (connectPromise) {
    return connectPromise;
  }

  connectPromise = (async () => {
    try {
      const sessionID = await sessionMgr.getOrCreateSessionID();
      const cfg = await getConfig();
      const ticket = await fetchWsTicket(cfg.apiBase, cfg.apiToken, sessionID);
      const ticketParam = ticket ? `&ticket=${encodeURIComponent(ticket)}` : '';

      ws = new WebSocket(`${cfg.wsBase}/ws?session_id=${encodeURIComponent(sessionID)}${ticketParam}`);
    } catch (err) {
      console.error('Failed to initialize WS connection:', err);
      setTimeout(() => {
        void connectWebSocket();
      }, 3000);
      return;
    }

    const socket = ws;
    socket.onopen = () => {
      console.log("🟢 WS Connected to Go Backend");
      chrome.runtime.sendMessage({ type: "WS_STATUS", status: "connected" }).catch(() => {});
    };

    socket.onmessage = async (event) => {
      try {
        const data = JSON.parse(event.data);
        if (data.type === "approval_request" && data.request_id) {
          chrome.runtime.sendMessage({ type: "APPROVAL_REQUEST", approval: data }).catch(() => {});
          return;
        }
        if (
          data.type === "stream_start" ||
          data.type === "stream_delta" ||
          data.type === "stream_end" ||
          data.type === "stream_cancelled" ||
          data.type === "stream_error"
        ) {
          chrome.runtime.sendMessage({ type: "STREAM_EVENT", event: data }).catch(() => {});
          return;
        }
        if (data.request_id && data.action) {
          handleToolAction(data);
          return;
        }
      } catch (e) {
        // It's a plain chat message from the AI
        chrome.runtime.sendMessage({ type: "AI_MESSAGE", text: event.data }).catch(() => {});
      }
    };

    socket.onclose = () => {
      if (ws === socket) {
        ws = null;
      }
      console.log("🔴 WS Disconnected, reconnecting...");
      chrome.runtime.sendMessage({ type: "WS_STATUS", status: "disconnected" }).catch(() => {});
      setTimeout(() => {
        void connectWebSocket();
      }, 3000);
    };

    socket.onerror = (err: any) => {
      console.error("WS Error:", err);
    };
  })().finally(() => {
    connectPromise = null;
  });

  return connectPromise;
}

async function handleToolAction(data: any) {
  if (data.request_id && !executedActions.claim(data.request_id)) {
    return;
  }
  try {
    const [tab] = await chrome.tabs.query({ active: true, currentWindow: true });
    if (!tab || !tab.id) {
      sendToolResponse(data.request_id, "Error: No active tab found.");
      return;
    }

    if (data.action === "navigate") {
      await chrome.tabs.update(tab.id, { url: data.target });
      sendToolResponse(data.request_id, "Navigation successful");
      return;
    }

    // Forward other actions to the content script
    const response = await chrome.tabs.sendMessage(tab.id, {
      type: "EXECUTE_ACTION",
      action: data.action,
      target: data.target,
      value: data.value
    });

    sendToolResponse(data.request_id, response.result || "Action executed");
  } catch (err: any) {
    sendToolResponse(data.request_id, `Error: ${err.message}`);
  }
}

function sendToolResponse(requestID: string, result: string) {
  if (ws && ws.readyState === WebSocket.OPEN) {
    ws.send(JSON.stringify({ request_id: requestID, result }));
  }
}

function waitForWebSocket(timeoutMs = 3000): Promise<boolean> {
  if (ws && ws.readyState === WebSocket.OPEN) {
    return Promise.resolve(true);
  }
  connectWebSocket();

  return new Promise((resolve) => {
    const start = Date.now();
    const timer = setInterval(() => {
      if (ws && ws.readyState === WebSocket.OPEN) {
        clearInterval(timer);
        resolve(true);
      } else if (Date.now() - start >= timeoutMs) {
        clearInterval(timer);
        resolve(false);
      }
    }, 50);
  });
}

// Listen for messages from the Side Panel
chrome.runtime.onMessage.addListener((message: any, _sender: any, sendResponse: any) => {
  if (message.type === "SEND_CHAT") {
    waitForWebSocket(3000).then((connected) => {
      if (connected && ws && ws.readyState === WebSocket.OPEN) {
        ws.send(JSON.stringify({
          type: "chat",
          request_id: message.request_id || "",
          text: message.text
        }));
        sendResponse({ success: true });
      } else {
        sendResponse({ success: false, error: "WS not connected" });
      }
    });
    return true; // Keep message channel open for async response
  } else if (message.type === "RECONNECT_WS") {
    if (ws) {
      try {
        ws.close();
      } catch {
        // Ignore close errors
      }
      ws = null;
    }
    connectWebSocket().then(() => sendResponse({ success: true }));
    return true;
  } else if (message.type === "CANCEL_STREAM") {
    if (ws && ws.readyState === WebSocket.OPEN) {
      ws.send(JSON.stringify({
        type: "cancel_request",
        request_id: message.request_id || ""
      }));
      sendResponse({ success: true });
    } else {
      sendResponse({ success: false, error: "WS not connected" });
    }
  } else if (message.type === "APPROVAL_RESPONSE") {
    if (message.request_id && !sentApprovals.claim(message.request_id)) {
      sendResponse({ success: true, duplicate: true });
      return;
    }
    if (ws && ws.readyState === WebSocket.OPEN) {
      ws.send(JSON.stringify({
        type: "approval_response",
        request_id: message.request_id,
        approved: message.approved
      }));
      sendResponse({ success: true });
    } else {
      sendResponse({ success: false, error: "WS not connected" });
    }
  } else if (message.type === "SYNC_TABS") {
    syncOpenTabs(sendResponse);
    return true; // Keep message channel open for async response
  } else if (message.type === "GET_WS_STATUS") {
    sendResponse({ status: ws?.readyState === WebSocket.OPEN ? "connected" : "disconnected" });
  }
});

async function syncOpenTabs(sendResponse: (resp: any) => void) {
  try {
    const tabs = await chrome.tabs.query({ currentWindow: true });
    const extracted: { url: string; title: string; content: string }[] = [];

    for (const tab of tabs) {
      if (!tab.id || !tab.url || tab.incognito) continue;
      if (
        tab.url.startsWith("chrome://") ||
        tab.url.startsWith("chrome-extension://") ||
        tab.url.startsWith("edge://") ||
        tab.url.startsWith("about:")
      ) {
        continue;
      }

      try {
        const res = await chrome.tabs.sendMessage(tab.id, {
          type: "EXECUTE_ACTION",
          action: "extract_content"
        });
        if (res && res.result && !res.result.startsWith("Error:")) {
          extracted.push({
            url: tab.url,
            title: tab.title || tab.url,
            content: res.result
          });
        }
      } catch {
        // Content script may not be injected on tabs opened before extension reload
      }
    }

    if (extracted.length === 0) {
      sendResponse({ success: true, indexed: 0, skipped: 0 });
      return;
    }

    const sessionID = await sessionMgr.getOrCreateSessionID();
    const cfg = await getConfig();
    const headers: Record<string, string> = { "Content-Type": "application/json" };
    if (cfg.apiToken) {
      headers["Authorization"] = `Bearer ${cfg.apiToken}`;
    }

    const resp = await fetch(`${cfg.apiBase}/remember/batch`, {
      method: "POST",
      headers,
      body: JSON.stringify({ session_id: sessionID, tabs: extracted })
    });

    if (!resp.ok) {
      const errText = await resp.text();
      sendResponse({ success: false, error: errText });
      return;
    }

    const data = await resp.json();
    sendResponse({ success: true, indexed: data.indexed ?? 0, skipped: data.skipped ?? 0 });
  } catch (err: any) {
    sendResponse({ success: false, error: err.message });
  }
}

// Initialize connection
connectWebSocket();
