// Tells TypeScript about the global 'chrome' variable
declare const chrome: any;

let ws: WebSocket | null = null;
const sessionID = "session_" + Date.now();

// Setup side panel behavior
chrome.sidePanel.setPanelBehavior({ openPanelOnActionClick: true }).catch(console.error);

function connectWebSocket() {
  if (ws && (ws.readyState === WebSocket.OPEN || ws.readyState === WebSocket.CONNECTING)) {
    return;
  }

  ws = new WebSocket(`ws://localhost:8080/ws?session_id=${sessionID}`);

  ws.onopen = () => {
    console.log("🟢 WS Connected to Go Backend");
    chrome.runtime.sendMessage({ type: "WS_STATUS", status: "connected" }).catch(() => {});
  };

  ws.onmessage = async (event) => {
    try {
      const data = JSON.parse(event.data);
      if (data.type === "approval_request" && data.request_id) {
        chrome.runtime.sendMessage({ type: "APPROVAL_REQUEST", approval: data }).catch(() => {});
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

  ws.onclose = () => {
    console.log("🔴 WS Disconnected, reconnecting...");
    chrome.runtime.sendMessage({ type: "WS_STATUS", status: "disconnected" }).catch(() => {});
    setTimeout(connectWebSocket, 3000);
  };

  ws.onerror = (err: any) => {
    console.error("WS Error:", err);
  };
}

async function handleToolAction(data: any) {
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
        ws.send(message.text);
        sendResponse({ success: true });
      } else {
        sendResponse({ success: false, error: "WS not connected" });
      }
    });
    return true; // Keep message channel open for async response
  } else if (message.type === "APPROVAL_RESPONSE") {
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

    const resp = await fetch("http://localhost:8080/remember/batch", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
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
