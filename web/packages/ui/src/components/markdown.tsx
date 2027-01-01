import DOMPurify from "dompurify";
import { marked } from "marked";
import * as React from "react";
import { cn } from "../utils/cn";

export interface MarkdownProps {
  /** Markdown source text (docs-portal-design.md 4.3). */
  body: string;
  className?: string;
  /**
   * Set only when body is first-party content the caller controls (generated
   * reference docs, handwritten guides committed to this repo): marked's HTML is
   * then rendered as is. Without it the HTML is sanitized with DOMPurify, so a
   * body that carries tenant input or LLM output (which can hold injected HTML)
   * is safe by default.
   */
  trusted?: boolean;
}

/**
 * Renders Markdown as HTML (docs-portal-design.md 4.3 - "軽量なMarkdownレンダラ").
 * The default is to sanitize; `trusted` opts out for first-party content.
 *
 * marked's output is plain HTML tags (h1, ul, pre, etc.) with no classes of
 * their own, and Tailwind's preflight reset strips the browser's default
 * heading/list/code styling - so without the @tailwindcss/typography `prose`
 * classes here, every element renders as indistinguishable plain text.
 */
export function Markdown({ body, className, trusted = false }: MarkdownProps): React.ReactElement {
  const html = React.useMemo(() => {
    const rendered = marked.parse(body, { async: false });
    return trusted ? rendered : DOMPurify.sanitize(rendered);
  }, [body, trusted]);
  return (
    <div
      className={cn("prose dark:prose-invert", className)}
      // biome-ignore lint/security/noDangerouslySetInnerHtml: html is DOMPurify-sanitized unless the caller sets `trusted` for first-party content (see the prop's doc comment).
      dangerouslySetInnerHTML={{ __html: html }}
    />
  );
}
