import { useEffect, useState } from 'react';
import type { ApprovalRequest, ChatMessage } from '../types/messages';

declare const chrome: any;

export function useCopilotChat() {
  const [messages, setMessages] = useState<ChatMessage[]>([]);
  const [wsStatus, setWsStatus] = useState<'connected' | 'disconnected' | 'connecting'>('connecting');
  const [pendingApproval, setPendingApproval] = useState<ApprovalRequest | null>(null);
  const [isSyncingTabs, setIsSyncingTabs] = useState(false);

  useEffect(() => {
    try {
      chrome.runtime.sendMessage({ type: "GET_WS_STATUS" }, (response: any) => {
        if (chrome.runtime.lastError) {
          console.warn("Background script not ready yet", chrome.runtime.lastError);
          return;
        }
        if (response && response.status) {
          setWsStatus(response.status);
        }
      });
    } catch (e) {
      console.warn("Message sending failed", e);
    }

    const messageListener = (message: any) => {
      if (message.type === "WS_STATUS") {
        setWsStatus(message.status);
        if (message.status === 'connected') {
          setMessages(prev => [...prev, { id: Date.now().toString(), sender: 'system', text: '⚡ Connected to AI Brain' }]);
        }
      } else if (message.type === "AI_MESSAGE") {
        setMessages(prev => [...prev, { id: Date.now().toString(), sender: 'ai', text: message.text }]);
      } else if (message.type === "APPROVAL_REQUEST") {
        setPendingApproval(message.approval);
      }
    };

    chrome.runtime.onMessage.addListener(messageListener);
    return () => chrome.runtime.onMessage.removeListener(messageListener);
  }, []);

  const addMessage = (message: ChatMessage) => {
    setMessages(prev => [...prev, message]);
  };

  const respondToApproval = (approved: boolean) => {
    if (!pendingApproval) return;
    const req = pendingApproval;
    setPendingApproval(null);

    chrome.runtime.sendMessage({
      type: "APPROVAL_RESPONSE",
      request_id: req.request_id,
      approved
    });

    setMessages(prev => [
      ...prev,
      {
        id: Date.now().toString(),
        sender: 'system',
        text: `${approved ? '✅ Approved' : '❌ Rejected'} action: ${req.action}${req.target ? ` (${req.target})` : ''}`
      }
    ]);
  };

  const syncOpenTabs = () => {
    if (isSyncingTabs) return;
    setIsSyncingTabs(true);
    chrome.runtime.sendMessage({ type: "SYNC_TABS" }, (response: any) => {
      setIsSyncingTabs(false);
      if (chrome.runtime.lastError || !response || !response.success) {
        const err = chrome.runtime.lastError?.message || response?.error || 'Failed to sync tabs';
        setMessages(prev => [...prev, { id: Date.now().toString(), sender: 'system', text: `⚠️ Tab Sync Error: ${err}` }]);
        return;
      }
      setMessages(prev => [
        ...prev,
        {
          id: Date.now().toString(),
          sender: 'system',
          text: `📚 Synced ${response.indexed} tab(s) into memory (${response.skipped} unchanged)`
        }
      ]);
    });
  };

  return {
    messages,
    wsStatus,
    pendingApproval,
    isSyncingTabs,
    addMessage,
    respondToApproval,
    syncOpenTabs
  };
}
