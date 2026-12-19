/**
 * Maps raw backend, LLM provider, and WebSocket errors into concise user-friendly messages.
 */
export function formatFriendlyError(rawError?: string): string {
  const raw = (rawError || '').trim();
  if (!raw) {
    return '⚠️ Something went wrong. Please try again.';
  }

  const lower = raw.toLowerCase();

  if (lower.includes('429') || lower.includes('rate limit')) {
    const retryMatch = raw.match(/try again in\s+([0-9.]+s)/i);
    if (retryMatch) {
      return `⏳ Rate limit reached on the AI provider. Please wait ~${retryMatch[1]} and try again.`;
    }
    return '⏳ Rate limit reached on the AI provider. Please wait a few seconds and try again.';
  }

  if (
    lower.includes('request timeout') ||
    lower.includes('network operation exceeded timeout') ||
    lower.includes('deadline exceeded')
  ) {
    return '⏱️ Request timed out waiting for the AI provider. Please try again.';
  }

  if (
    lower.includes('ws not connected') ||
    lower.includes('failed to reach api server') ||
    lower.includes('connection refused') ||
    lower.includes('network error')
  ) {
    return '🔌 Cannot reach the Copilot backend. Check that the server is running and connected.';
  }

  if (lower.includes('401') || lower.includes('403') || lower.includes('unauthorized')) {
    return '🔒 Authentication failed. Check your API Token in Settings (⚙️).';
  }

  return `⚠️ Error: ${raw}`;
}
