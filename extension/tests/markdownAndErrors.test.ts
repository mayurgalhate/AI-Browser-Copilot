import { describe, it, expect } from 'vitest';
import { createElement } from 'react';
import { renderToStaticMarkup } from 'react-dom/server';
import { MarkdownMessage, sanitizeMarkdownInput } from '../src/components/MarkdownMessage';
import { formatFriendlyError } from '../src/utils/formatError';

describe('MarkdownMessage', () => {
  it('renders headings, bold, lists, and GFM tables with horizontal scroll wrapper', () => {
    const md = `# Summary\n\n**Key points:**\n- Item one\n\n| Col A | Col B |\n| --- | --- |\n| Val 1<br>Val 2 | [Docs](https://example.com) |`;
    const html = renderToStaticMarkup(createElement(MarkdownMessage, { content: md }));

    expect(html).toContain('<h1');
    expect(html).toContain('<strong');
    expect(html).toContain('<ul');
    expect(html).toContain('<table');
    expect(html).toContain('overflow-x-auto');
    expect(html).toContain('Val 1 Val 2');
    expect(html).toContain('href="https://example.com"');
    expect(html).toContain('rel="noopener noreferrer"');
  });

  it('does not render raw HTML or unsafe javascript: links', () => {
    const unsafe = `Hello <script>alert(1)</script> [click](javascript:alert(1))`;
    const html = renderToStaticMarkup(createElement(MarkdownMessage, { content: unsafe }));

    expect(html).not.toContain('<script>');
    expect(html).not.toContain('href="javascript:');
  });

  it('sanitizes <br> variants safely', () => {
    expect(sanitizeMarkdownInput('a<br>b<br />c')).toBe('a b c');
  });
});

describe('formatFriendlyError', () => {
  it('formats rate limits, timeouts, connection errors, and auth errors cleanly', () => {
    expect(
      formatFriendlyError('API returned unexpected status code: 429: Rate limit reached... Please try again in 8.6s.')
    ).toContain('~8.6s');
    expect(formatFriendlyError('request timeout: network operation exceeded timeout')).toContain(
      'Request timed out'
    );
    expect(formatFriendlyError('WS not connected')).toContain('Cannot reach the Copilot backend');
    expect(formatFriendlyError('401 Unauthorized')).toContain('Authentication failed');
    expect(formatFriendlyError('some custom error')).toBe('⚠️ Error: some custom error');
  });
});
