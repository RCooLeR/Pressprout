import type { ReactNode } from "react";
import { link } from "./api";
import type { Block, List, Run } from "./api";

function Runs({ runs, base }: { runs: Run[]; base: string }) {
  return (
    <>
      {runs.map((r, i) => {
        let node: ReactNode = r.text;
        if (r.code) node = <code>{node}</code>;
        if (r.bold) node = <strong>{node}</strong>;
        if (r.italic) node = <em>{node}</em>;
        if (r.strike) node = <s>{node}</s>;
        if (r.superscript) node = <sup>{node}</sup>;
        if (r.subscript) node = <sub>{node}</sub>;
        const href = link(r.href, base);
        if (href) {
          node = (
            <a
              href={href}
              target={r.target === "_blank" ? "_blank" : undefined}
              rel={r.target === "_blank" ? "noopener noreferrer" : undefined}
            >
              {node}
            </a>
          );
        }
        return <span key={i}>{node}{r.break && <br />}</span>;
      })}
    </>
  );
}
function ListView({ list, base }: { list: List; base: string }) {
  const items = list.items.map((item, i) => (
    <li key={i}>
      <Runs runs={item.runs} base={base} />
      {item.list && <ListView list={item.list} base={base} />}
    </li>
  ));
  return list.ordered
    ? (
      <ol start={list.start} reversed={list.reversed} type={list.type}>
        {items}
      </ol>
    )
    : <ul>{items}</ul>;
}
export function Blocks({ blocks, base }: { blocks: Block[]; base: string }) {
  return (
    <>
      {blocks.map((b, i) => {
        if (b.type === "heading") {
          const level = Math.min(6, Math.max(2, b.level || 2));
          if (level === 2) {
            return (
              <h2 key={i}>
                {b.paragraphs?.[0]
                  ? <Runs runs={b.paragraphs[0]} base={base} />
                  : b.text}
              </h2>
            );
          }
          if (level === 3) {
            return (
              <h3 key={i}>
                {b.paragraphs?.[0]
                  ? <Runs runs={b.paragraphs[0]} base={base} />
                  : b.text}
              </h3>
            );
          }
          if (level === 4) {
            return (
              <h4 key={i}>
                {b.paragraphs?.[0]
                  ? <Runs runs={b.paragraphs[0]} base={base} />
                  : b.text}
              </h4>
            );
          }
          if (level === 5) {
            return (
              <h5 key={i}>
                {b.paragraphs?.[0]
                  ? <Runs runs={b.paragraphs[0]} base={base} />
                  : b.text}
              </h5>
            );
          }
          return (
            <h6 key={i}>
              {b.paragraphs?.[0]
                ? <Runs runs={b.paragraphs[0]} base={base} />
                : b.text}
            </h6>
          );
        }
        if (
          b.type === "paragraph" || b.type === "rich-text" ||
          b.type === "blockquote"
        ) {
          const paragraphs = (b.paragraphs || []).map((p, j) => (
            <p key={j}>
              <Runs runs={p} base={base} />
            </p>
          ));
          return b.type === "blockquote"
            ? <blockquote key={i}>{paragraphs}</blockquote>
            : (
              <div key={i}>
                {paragraphs.length ? paragraphs : <p>{b.text}</p>}
              </div>
            );
        }
        if (b.type === "list" && b.list) {
          return <ListView key={i} list={b.list} base={base} />;
        }
        if (b.type === "image" && b.image) {
          const src = link(b.image.url, base);
          return src
            ? (
              <figure key={i}>
                <img
                  src={src}
                  width={b.image.width}
                  height={b.image.height}
                  alt={b.decorative ? "" : b.alt || ""}
                />
                {b.caption && <figcaption>{b.caption}</figcaption>}
              </figure>
            )
            : null;
        }
        return null;
      })}
    </>
  );
}
