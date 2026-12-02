import { link, localPath } from "./api";
import type { Nav } from "./api";
import { move } from "./routing";

export function NavLinks(
  { items, base, locale }: { items: Nav[]; base: string; locale: string },
) {
  return (
    <ul>
      {items.map((item, i) => {
        const href = link(item.url, base), path = localPath(item.url, base);
        return (
          <li key={i}>
            {href
              ? (
                <a
                  href={href}
                  target={item.new_tab ? "_blank" : undefined}
                  rel={item.new_tab ? "noopener noreferrer" : item.rel}
                  onClick={(e) => {
                    if (
                      path && !item.new_tab && !e.metaKey && !e.ctrlKey &&
                      !e.shiftKey && !e.altKey
                    ) {
                      e.preventDefault();
                      move(locale, path);
                    }
                  }}
                >
                  {item.label}
                </a>
              )
              : <span>{item.label}</span>}
            {item.children && item.children.length > 0 && (
              <NavLinks items={item.children} base={base} locale={locale} />
            )}
          </li>
        );
      })}
    </ul>
  );
}
