import ReactMarkdown from 'react-markdown';
import remarkGfm from 'remark-gfm';

interface MarkdownMessageProps {
  content: string;
}

function isSafeHref(href?: string): boolean {
  if (!href) return false;
  if (href.startsWith('#')) return true;
  try {
    const parsed = new URL(href);
    return parsed.protocol === 'http:' || parsed.protocol === 'https:' || parsed.protocol === 'mailto:';
  } catch {
    return false;
  }
}

export function sanitizeMarkdownInput(raw: string): string {
  // LLMs occasionally emit <br> inside GFM table cells; convert safely without enabling raw HTML.
  return raw.replace(/<br\s*\/?>/gi, ' ');
}

export function MarkdownMessage({ content }: MarkdownMessageProps) {
  const normalized = sanitizeMarkdownInput(content);

  return (
    <div className="markdown-body break-words text-[13px] leading-relaxed text-slate-100">
      <ReactMarkdown
        remarkPlugins={[remarkGfm]}
        components={{
          h1: ({ children }) => (
            <h1 className="text-base font-bold text-white mt-2.5 mb-1 first:mt-0">{children}</h1>
          ),
          h2: ({ children }) => (
            <h2 className="text-sm font-bold text-white mt-2.5 mb-1 first:mt-0">{children}</h2>
          ),
          h3: ({ children }) => (
            <h3 className="text-[13px] font-semibold text-indigo-200 mt-2 mb-1 first:mt-0">{children}</h3>
          ),
          p: ({ children }) => <p className="my-1.5 first:mt-0 last:mb-0">{children}</p>,
          ul: ({ children }) => <ul className="my-1.5 list-disc pl-4 space-y-1">{children}</ul>,
          ol: ({ children }) => <ol className="my-1.5 list-decimal pl-4 space-y-1">{children}</ol>,
          li: ({ children }) => <li className="leading-relaxed">{children}</li>,
          strong: ({ children }) => <strong className="font-semibold text-white">{children}</strong>,
          blockquote: ({ children }) => (
            <blockquote className="my-2 border-l-2 border-indigo-400/60 pl-3 text-slate-300 italic">
              {children}
            </blockquote>
          ),
          a: ({ href, children }) =>
            isSafeHref(href) ? (
              <a
                href={href}
                target="_blank"
                rel="noopener noreferrer"
                className="text-indigo-300 underline hover:text-indigo-200 break-all"
              >
                {children}
              </a>
            ) : (
              <span className="text-slate-300">{children}</span>
            ),
          table: ({ children }) => (
            <div className="my-2 w-full overflow-x-auto rounded-lg border border-white/10 bg-black/25">
              <table className="min-w-full border-collapse text-left text-xs">{children}</table>
            </div>
          ),
          thead: ({ children }) => <thead className="bg-white/10">{children}</thead>,
          th: ({ children }) => (
            <th className="px-2.5 py-1.5 font-semibold text-slate-100 border-b border-white/10 whitespace-nowrap">
              {children}
            </th>
          ),
          td: ({ children }) => (
            <td className="px-2.5 py-1.5 text-slate-200 border-b border-white/5 align-top">
              {children}
            </td>
          ),
          pre: ({ children }) => (
            <pre className="my-2 w-full overflow-x-auto rounded-lg bg-black/50 p-2.5 text-[11px] font-mono border border-white/10 text-slate-200">
              {children}
            </pre>
          ),
          code: ({ className, children }) => {
            const isBlock = Boolean(className);
            return isBlock ? (
              <code className="font-mono text-[11px]">{children}</code>
            ) : (
              <code className="px-1 py-0.5 rounded bg-black/40 text-indigo-200 font-mono text-[11px]">
                {children}
              </code>
            );
          },
        }}
      >
        {normalized}
      </ReactMarkdown>
    </div>
  );
}
