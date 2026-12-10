function escapeHtml(raw: string): string {
  return raw
    .replace(/&/g, '&amp;')
    .replace(/</g, '&lt;')
    .replace(/>/g, '&gt;')
    .replace(/"/g, '&quot;')
    .replace(/'/g, '&#39;');
}

function renderInline(escaped: string): string {
  const codeSpans: string[] = [];
  let text = escaped.replace(/`([^`]+)`/g, (_m, code) => {
    const idx = codeSpans.length;
    codeSpans.push(`<code>${code}</code>`);
    return `\u0000CODE${idx}\u0000`;
  });

  text = text.replace(/\[([^\]]+)\]\((https?:\/\/[^\s)]+)\)/g, (_m, label, url) => {
    return `<a href="${url}" target="_blank" rel="noopener noreferrer">${label}</a>`;
  });

  text = text.replace(/\*\*([^*]+)\*\*/g, '<strong>$1</strong>');
  text = text.replace(/__([^_]+)__/g, '<strong>$1</strong>');
  text = text.replace(/~~([^~]+)~~/g, '<del>$1</del>');
  text = text.replace(/(^|[^*])\*([^*]+)\*(?!\*)/g, '$1<em>$2</em>');
  text = text.replace(/(^|[^_])_([^_]+)_(?!_)/g, '$1<em>$2</em>');

  text = text.replace(/\u0000CODE(\d+)\u0000/g, (_m, i) => codeSpans[Number(i)] ?? '');
  return text;
}

const MAX_MARKDOWN_CACHE_SIZE = 500;
const markdownCache = new Map<string, string>();

export function renderMarkdown(source: string): string {
  if (!source) return '';

  const cached = markdownCache.get(source);
  if (cached !== undefined) {
    markdownCache.delete(source);
    markdownCache.set(source, cached);
    return cached;
  }

  const normalized = source.replace(/\r\n?/g, '\n');
  const codeBlocks: string[] = [];

  const withPlaceholders = normalized.replace(/```([a-zA-Z0-9_-]*)\n([\s\S]*?)```/g, (_m, lang, code) => {
    const idx = codeBlocks.length;
    const langAttr = lang ? ` class="language-${escapeHtml(lang)}"` : '';
    codeBlocks.push(`<pre><code${langAttr}>${escapeHtml(code.replace(/\n$/, ''))}</code></pre>`);
    return `\n\u0000BLOCK${idx}\u0000\n`;
  });

  const lines = withPlaceholders.split('\n');
  const out: string[] = [];
  const listStack: Array<{ type: 'ul' | 'ol'; indent: number; liOpen: boolean }> = [];
  let inQuote = false;
  let paragraph: string[] = [];

  const flushParagraph = () => {
    if (paragraph.length > 0) {
      out.push(`<p>${renderInline(escapeHtml(paragraph.join('\n'))).replace(/\n/g, '<br>')}</p>`);
      paragraph = [];
    }
  };

  const closeListToDepth = (targetDepth: number) => {
    while (listStack.length > targetDepth) {
      const top = listStack.pop()!;
      if (top.liOpen) {
        out.push('</li>');
      }
      out.push(top.type === 'ul' ? '</ul>' : '</ol>');
    }
  };

  const closeLists = () => closeListToDepth(0);

  const closeQuote = () => {
    if (inQuote) {
      out.push('</blockquote>');
      inQuote = false;
    }
  };

  const isListLine = (line: string): boolean => {
    return /^(\s*)([-*+]|(\d+)\.)\s+(.*)$/.test(line);
  };

  for (let i = 0; i < lines.length; i++) {
    const rawLine = lines[i];
    const trimmed = rawLine.trim();

    const blockMatch = trimmed.match(/^\u0000BLOCK(\d+)\u0000$/);
    if (blockMatch) {
      flushParagraph();
      closeLists();
      closeQuote();
      out.push(codeBlocks[Number(blockMatch[1])] ?? '');
      continue;
    }

    if (trimmed === '') {
      flushParagraph();
      closeQuote();
      if (listStack.length > 0) {
        let nextNonEmpty = '';
        for (let j = i + 1; j < lines.length; j++) {
          if (lines[j].trim() !== '') {
            nextNonEmpty = lines[j];
            break;
          }
        }
        if (!isListLine(nextNonEmpty)) {
          closeLists();
        }
      }
      continue;
    }

    if (/^(-{3,}|\*{3,}|_{3,})$/.test(trimmed)) {
      flushParagraph();
      closeLists();
      closeQuote();
      out.push('<hr>');
      continue;
    }

    const headingMatch = rawLine.match(/^(#{1,6})\s+(.*)$/);
    if (headingMatch) {
      flushParagraph();
      closeLists();
      closeQuote();
      const level = headingMatch[1].length;
      out.push(`<h${level}>${renderInline(escapeHtml(headingMatch[2]))}</h${level}>`);
      continue;
    }

    const quoteMatch = rawLine.match(/^>\s?(.*)$/);
    if (quoteMatch) {
      flushParagraph();
      closeLists();
      if (!inQuote) {
        out.push('<blockquote>');
        inQuote = true;
      }
      out.push(`<p>${renderInline(escapeHtml(quoteMatch[1]))}</p>`);
      continue;
    }
    closeQuote();

    const ulMatch = rawLine.match(/^(\s*)[-*+]\s+(.*)$/);
    const olMatch = rawLine.match(/^(\s*)(\d+)\.\s+(.*)$/);
    if (ulMatch || olMatch) {
      flushParagraph();
      const indent = (ulMatch ? ulMatch[1] : olMatch![1]).replace(/\t/g, '  ').length;
      const type: 'ul' | 'ol' = ulMatch ? 'ul' : 'ol';
      const startNum = olMatch ? Number(olMatch[2]) : 1;
      const itemRaw = ulMatch ? ulMatch[2] : olMatch![3];

      while (listStack.length > 0 && listStack[listStack.length - 1].indent > indent) {
        closeListToDepth(listStack.length - 1);
      }

      if (listStack.length > 0 && listStack[listStack.length - 1].indent === indent && listStack[listStack.length - 1].type !== type) {
        closeListToDepth(listStack.length - 1);
      }

      if (listStack.length === 0 || listStack[listStack.length - 1].indent < indent) {
        const openTag = type === 'ol' && startNum !== 1 ? `<ol start="${startNum}">` : `<${type}>`;
        out.push(openTag);
        listStack.push({ type, indent, liOpen: false });
      } else if (listStack[listStack.length - 1].liOpen) {
        out.push('</li>');
        listStack[listStack.length - 1].liOpen = false;
      }

      const top = listStack[listStack.length - 1];
      if (type === 'ul') {
        const taskChecked = itemRaw.match(/^\[[xX]\]\s+(.*)$/);
        const taskUnchecked = itemRaw.match(/^\[ \]\s+(.*)$/);
        if (taskChecked) {
          out.push(`<li class="task-item"><input type="checkbox" checked disabled> ${renderInline(escapeHtml(taskChecked[1]))}`);
        } else if (taskUnchecked) {
          out.push(`<li class="task-item"><input type="checkbox" disabled> ${renderInline(escapeHtml(taskUnchecked[1]))}`);
        } else {
          out.push(`<li>${renderInline(escapeHtml(itemRaw))}`);
        }
      } else {
        out.push(`<li>${renderInline(escapeHtml(itemRaw))}`);
      }
      top.liOpen = true;
      continue;
    }

    closeLists();
    paragraph.push(rawLine);
  }

  flushParagraph();
  closeLists();
  closeQuote();

  const result = out.join('\n');
  if (markdownCache.size >= MAX_MARKDOWN_CACHE_SIZE) {
    const oldestKey = markdownCache.keys().next().value;
    if (oldestKey !== undefined) {
      markdownCache.delete(oldestKey);
    }
  }
  markdownCache.set(source, result);
  return result;
}
