import type MarkdownIt from 'markdown-it';

type MarkdownToken = ReturnType<MarkdownIt['parse']>[number];

export function messageAttachmentPath(href: string | undefined): string | undefined {
  // Cards only navigate to the attachment endpoint. Ignore presentation parameters
  // (such as ?download=1) when comparing a Markdown reference to a card.
  if (!href || /[\s\\\u0000-\u001f\u007f]/.test(href)) return;
  return /^(\/api\/files\/[A-Za-z0-9_-]+|\/api\/shared\/[A-Za-z0-9_-]+\/attachments\/[A-Za-z0-9_-]+)(?:[?#].*)?$/.exec(href)?.[1];
}

export function markdownAttachmentPath(token: MarkdownToken): string | undefined {
  if (token.type === 'link_open') return messageAttachmentPath(token.attrGet('href') || '');
  if (token.type === 'image') return messageAttachmentPath(token.attrGet('src') || '');
}

export function hideMarkdownAttachments(tokens: MarkdownToken[], paths: ReadonlySet<string>): MarkdownToken[] {
  const matches = (token: MarkdownToken) => {
    const path = markdownAttachmentPath(token);
    return path !== undefined && paths.has(path);
  };
  const isVisible = (token: MarkdownToken) => token.type === 'text'
    ? Boolean(token.content.trim())
    : token.nesting === 0 && token.type !== 'softbreak' && token.type !== 'hardbreak';
  const containers = new Set(['bullet_list', 'ordered_list', 'list_item', 'blockquote']);
  const stack: { index: number; removedContent?: boolean }[] = [];
  const result: MarkdownToken[] = [];
  for (let index = 0; index < tokens.length; index++) {
    const block = tokens[index];
    if (containers.has(block.type.replace(/_(open|close)$/, ''))) {
      if (block.nesting === 1) stack.push({ index: result.length });
      if (block.nesting === -1) {
        const container = stack.pop();
        if (container?.removedContent && container.index === result.length - 1) {
          result.pop();
          if (stack.length) stack[stack.length - 1].removedContent = true;
          continue;
        }
      }
    }
    const children = block.type === 'inline' ? block.children : null;
    if (children?.some(matches)) {
      const inline: MarkdownToken[] = [];
      let hasOtherContent = false;
      for (let cursor = 0; cursor < children.length; cursor++) {
        const token = children[cursor];
        if (token.type === 'link_open') {
          const end = children.findIndex((child, position) => position > cursor && child.type === 'link_close');
          if (end >= 0) {
            const matchingLink = matches(token);
            const label = children.slice(cursor + 1, end).filter(child => {
              if (!matches(child)) return true;
              if (matchingLink) return false;
              // An unrelated link wrapped around a duplicate image remains usable.
              child.type = 'text';
              child.content ||= '图片';
              return true;
            });
            if (matchingLink) {
              // Keep labels readable when the link was written into a sentence,
              // and retain any image that does not correspond to an attachment.
              inline.push(...label);
              hasOtherContent ||= label.some(child => child.type === 'image');
            } else {
              inline.push(token, ...label, children[end]);
              hasOtherContent = true;
            }
            cursor = end;
            continue;
          }
        }
        if (!matches(token)) {
          inline.push(token);
          hasOtherContent ||= isVisible(token);
        }
      }
      if (!hasOtherContent) {
        const open = result[result.length - 1];
        if ((open?.type === 'paragraph_open' && tokens[index + 1]?.type === 'paragraph_close')
          || (open?.type === 'heading_open' && tokens[index + 1]?.type === 'heading_close' && !inline.some(isVisible))) {
          result.pop();
          if (stack.length) stack[stack.length - 1].removedContent = true;
          index++;
          continue;
        }
      }
      block.children = inline;
    }
    result.push(block);
  }
  return result;
}
