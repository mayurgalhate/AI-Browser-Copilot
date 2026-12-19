import { useState, useRef, useEffect } from 'react';
import { useCopilotChat } from './hooks/useCopilotChat';
import { loadBackendConfig, saveBackendConfig } from './config/backendConfig';
import { MarkdownMessage } from './components/MarkdownMessage';
import { formatFriendlyError } from './utils/formatError';

declare const chrome: any;

function App() {
  const {
    messages,
    wsStatus,
    pendingApproval,
    isSyncingTabs,
    activeRequestID,
    addMessage,
    startStreamRequest,
    clearActiveRequest,
    cancelActiveStream,
    respondToApproval,
    syncOpenTabs
  } = useCopilotChat();
  const [input, setInput] = useState('');
  const [mode, setMode] = useState<'ask' | 'act'>('ask');
  const [showSettings, setShowSettings] = useState(false);
  const [backendUrlInput, setBackendUrlInput] = useState('http://localhost:8080');
  const [apiTokenInput, setApiTokenInput] = useState('');
  const [settingsError, setSettingsError] = useState('');
  const messagesEndRef = useRef<HTMLDivElement>(null);

  useEffect(() => {
    if (!chrome?.storage?.local) return;
    loadBackendConfig((keys) => chrome.storage.local.get(keys)).then((cfg) => {
      setBackendUrlInput(cfg.apiBase);
      setApiTokenInput(cfg.apiToken);
    });
  }, []);

  const handleSaveSettings = async () => {
    try {
      setSettingsError('');
      await saveBackendConfig(
        (items) => chrome.storage.local.set(items),
        backendUrlInput,
        apiTokenInput
      );
      setShowSettings(false);
      chrome.runtime?.sendMessage?.({ type: 'RECONNECT_WS' });
    } catch (err: any) {
      setSettingsError(err?.message || 'Invalid settings');
    }
  };

  useEffect(() => {
    messagesEndRef.current?.scrollIntoView({ behavior: 'smooth' });
  }, [messages]);

  const sendMessage = () => {
    if (input.trim() === '') return;
    
    chrome.tabs.query({ active: true, currentWindow: true }, (tabs: any[]) => {
      const currentTab = tabs[0];
      const contextStr = currentTab ? `\n\n[Context: User is currently on URL: ${currentTab.url} with Title: "${currentTab.title}"]` : '';
      
      let payload = input + contextStr;
      if (mode === 'act') {
        payload = `[ACT MODE] ${payload}`;
      } else {
        payload = `[ASK MODE] ${payload}`;
      }

      const requestID = `req_${crypto.randomUUID()}`;
      addMessage({ id: `user_${requestID}`, sender: 'user', text: input });
      startStreamRequest(requestID);
      setInput('');

      try {
        chrome.runtime.sendMessage({ type: "SEND_CHAT", request_id: requestID, text: payload }, (response: any) => {
          if (chrome.runtime.lastError) {
            console.warn("Background script not ready yet", chrome.runtime.lastError);
            clearActiveRequest(requestID);
            addMessage({ id: `err_${requestID}`, sender: 'system', text: '⚠️ Connection Error: Background script not ready.' });
            return;
          }
          if (!response || !response.success) {
            clearActiveRequest(requestID);
            addMessage({
              id: `err_${requestID}`,
              sender: 'system',
              text: formatFriendlyError(response?.error || 'Connection error')
            });
          }
        });
      } catch (e) {
        console.warn("Message sending failed", e);
        clearActiveRequest(requestID);
        addMessage({ id: `err_${requestID}`, sender: 'system', text: '⚠️ Extension Context Invalidated. Please reload.' });
      }
    });
  };

  return (
    <div className="flex flex-col h-screen w-full font-sans overflow-hidden text-slate-200">
      
      {/* Header */}
      <div className="flex items-center justify-between p-4 border-b border-white/10 bg-white/5 backdrop-blur-md">
        <div className="flex items-center gap-3">
          <div className="w-8 h-8 rounded-full bg-gradient-to-tr from-indigo-500 to-purple-500 flex items-center justify-center shadow-lg shadow-indigo-500/30">
            <svg className="w-4 h-4 text-white" fill="none" viewBox="0 0 24 24" stroke="currentColor">
              <path strokeLinecap="round" strokeLinejoin="round" strokeWidth={2} d="M13 10V3L4 14h7v7l9-11h-7z" />
            </svg>
          </div>
          <div>
            <h1 className="text-lg font-bold tracking-tight text-white">Copilot</h1>
            <p className="text-[10px] uppercase tracking-wider text-indigo-300 font-semibold opacity-80">
              {wsStatus === 'connected' ? '🟢 Online' : '🔴 Offline'}
            </p>
          </div>
        </div>

        {/* Mode Toggle & Sync Tabs */}
        <div className="flex items-center gap-2">
          <button
            onClick={syncOpenTabs}
            disabled={isSyncingTabs || wsStatus !== 'connected'}
            title="Index all open tabs for Ask-mode RAG"
            className="px-2.5 py-1 text-[11px] font-medium rounded-full bg-white/10 hover:bg-white/20 text-slate-200 border border-white/10 disabled:opacity-40 transition-colors"
          >
            {isSyncingTabs ? 'Syncing...' : 'Sync Tabs'}
          </button>
          <div className="flex bg-black/40 rounded-full p-1 border border-white/5">
          <button 
            onClick={() => setMode('ask')}
            className={`px-3 py-1 text-xs font-medium rounded-full transition-all ${mode === 'ask' ? 'bg-indigo-500 text-white shadow-md shadow-indigo-500/20' : 'text-slate-400 hover:text-white'}`}
          >
            Ask
          </button>
          <button 
            onClick={() => setMode('act')}
            className={`px-3 py-1 text-xs font-medium rounded-full transition-all ${mode === 'act' ? 'bg-purple-500 text-white shadow-md shadow-purple-500/20' : 'text-slate-400 hover:text-white'}`}
          >
            Act
          </button>
          </div>
          <button
            onClick={() => setShowSettings((prev) => !prev)}
            title="Backend Settings"
            className="p-1.5 rounded-full bg-white/10 hover:bg-white/20 text-slate-200 border border-white/10 transition-colors text-xs"
          >
            ⚙️
          </button>
        </div>
      </div>

      {showSettings && (
        <div className="p-3 border-b border-white/10 bg-black/40 space-y-2 text-xs">
          <div>
            <label className="block text-slate-400 mb-1">Backend URL</label>
            <input
              type="text"
              value={backendUrlInput}
              onChange={(e) => setBackendUrlInput(e.target.value)}
              placeholder="http://localhost:8080"
              className="w-full px-2.5 py-1.5 rounded bg-black/50 border border-white/10 text-slate-200 focus:outline-none focus:border-indigo-400"
            />
          </div>
          <div>
            <label className="block text-slate-400 mb-1">API Token (optional in dev)</label>
            <input
              type="password"
              value={apiTokenInput}
              onChange={(e) => setApiTokenInput(e.target.value)}
              placeholder="Bearer token"
              className="w-full px-2.5 py-1.5 rounded bg-black/50 border border-white/10 text-slate-200 focus:outline-none focus:border-indigo-400"
            />
          </div>
          {settingsError && <p className="text-red-400">{settingsError}</p>}
          <div className="flex justify-end gap-2">
            <button
              onClick={() => setShowSettings(false)}
              className="px-2.5 py-1 rounded bg-white/10 hover:bg-white/20 text-slate-300"
            >
              Cancel
            </button>
            <button
              onClick={handleSaveSettings}
              className="px-2.5 py-1 rounded bg-indigo-500 hover:bg-indigo-600 text-white font-medium"
            >
              Save &amp; Reconnect
            </button>
          </div>
        </div>
      )}
      
      {/* Messages Area */}
      <div className="flex-1 overflow-y-auto p-4 space-y-4 select-text">
        {messages.length === 0 && (
          <div className="h-full flex flex-col items-center justify-center text-center opacity-50 space-y-3">
            <div className="w-16 h-16 rounded-full bg-white/5 flex items-center justify-center mb-2">
              <span className="text-2xl">✨</span>
            </div>
            <p className="text-sm max-w-[200px]">How can I help you navigate or understand the web today?</p>
          </div>
        )}
        
        {messages.map((msg) => {
          const isUser = msg.sender === 'user';
          const isSystem = msg.sender === 'system';
          
          if (isSystem) {
            return (
              <div key={msg.id} className="flex justify-center my-2">
                <span className="max-w-[90%] break-words text-[11px] font-mono tracking-wider text-slate-400 bg-black/30 px-3 py-1.5 rounded-xl border border-white/5 select-text">
                  {msg.text}
                </span>
              </div>
            );
          }

          return (
            <div key={msg.id} className={`flex ${isUser ? 'justify-end' : 'justify-start'}`}>
              {!isUser && (
                <div className="w-6 h-6 rounded-full bg-gradient-to-tr from-indigo-500 to-purple-500 mt-1 mr-2 flex-shrink-0 flex items-center justify-center">
                  <span className="text-[10px]">AI</span>
                </div>
              )}
              <div className={`min-w-0 max-w-[85%] rounded-2xl px-4 py-2.5 text-[13px] leading-relaxed shadow-sm ${
                isUser 
                  ? 'bg-gradient-to-r from-blue-600 to-indigo-600 text-white rounded-tr-sm border border-blue-500/50 whitespace-pre-wrap' 
                  : 'bg-white/10 text-slate-100 rounded-tl-sm border border-white/10 backdrop-blur-sm'
              }`}>
                {isUser ? (
                  msg.text
                ) : msg.text ? (
                  <MarkdownMessage content={msg.text} />
                ) : (
                  <span className="text-slate-400 italic animate-pulse">Thinking...</span>
                )}
              </div>
            </div>
          );
        })}
        <div ref={messagesEndRef} />
      </div>

      {/* Human-in-the-Loop Approval Banner */}
      {pendingApproval && (
        <div className="mx-4 mb-2 p-3 rounded-xl bg-amber-500/10 border border-amber-400/30 text-xs space-y-2">
          <div className="font-semibold text-amber-300">
            Approval Required: <span className="font-mono">{pendingApproval.action}</span>
          </div>
          {pendingApproval.target && (
            <div className="text-slate-300 font-mono break-all">Target: {pendingApproval.target}</div>
          )}
          {pendingApproval.value && (
            <div className="text-slate-300 font-mono break-all">Value: {pendingApproval.value}</div>
          )}
          <div className="flex gap-2 pt-1">
            <button
              onClick={() => respondToApproval(true)}
              className="flex-1 py-1.5 rounded-lg bg-emerald-600 hover:bg-emerald-500 text-white font-medium transition-colors"
            >
              Approve
            </button>
            <button
              onClick={() => respondToApproval(false)}
              className="flex-1 py-1.5 rounded-lg bg-rose-600/80 hover:bg-rose-500 text-white font-medium transition-colors"
            >
              Reject
            </button>
          </div>
        </div>
      )}

      {/* Input Area */}
      <div className="p-4 border-t border-white/10 bg-black/20">
        <div className="flex items-center gap-2 bg-white/5 border border-white/10 rounded-2xl p-1.5 focus-within:border-indigo-500/50 focus-within:bg-white/10 transition-all shadow-inner shadow-black/20">
          <input 
            type="text" 
            value={input}
            onChange={(e) => setInput(e.target.value)}
            onKeyDown={(e) => e.key === 'Enter' && sendMessage()}
            placeholder={mode === 'ask' ? "Ask about this page..." : "Tell me what to do..."}
            className="flex-1 bg-transparent border-none outline-none text-[13px] px-3 py-1.5 text-white placeholder:text-slate-500"
            disabled={wsStatus !== 'connected'}
          />
          {activeRequestID ? (
            <button
              onClick={cancelActiveStream}
              title="Stop generation"
              className="w-8 h-8 rounded-full bg-rose-600 text-white flex items-center justify-center hover:bg-rose-500 transition-colors flex-shrink-0 shadow-lg shadow-rose-500/20"
            >
              <svg className="w-3.5 h-3.5" fill="currentColor" viewBox="0 0 24 24">
                <rect x="6" y="6" width="12" height="12" rx="2" />
              </svg>
            </button>
          ) : (
            <button
              onClick={sendMessage}
              disabled={!input.trim() || wsStatus !== 'connected'}
              className="w-8 h-8 rounded-full bg-indigo-500 text-white flex items-center justify-center hover:bg-indigo-400 disabled:opacity-50 disabled:hover:bg-indigo-500 transition-colors flex-shrink-0 shadow-lg shadow-indigo-500/20"
            >
              <svg className="w-4 h-4 ml-0.5" fill="none" viewBox="0 0 24 24" stroke="currentColor">
                <path strokeLinecap="round" strokeLinejoin="round" strokeWidth={2} d="M12 19l9 2-9-18-9 18 9-2zm0 0v-8" />
              </svg>
            </button>
          )}
        </div>
      </div>
    </div>
  );
}

export default App;