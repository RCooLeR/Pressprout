import {useEffect, useState} from "react";

export type Labels = {title: string; size: string; standard: string; large: string;
  appearance: string; system: string; light: string; dark: string; outline: string};
export type Section = {id: string; title: string};

// These controls affect presentation only. No content, cookies, storage or
// network credentials are owned by this island.
export function ReadingTools({labels, sections}: {labels: Labels; sections: Section[]}) {
  const [size, setSize] = useState("standard");
  const [appearance, setAppearance] = useState("system");
  useEffect(() => {
    document.documentElement.dataset.readingSize = size;
    document.documentElement.dataset.readingAppearance = appearance;
    return () => {
      delete document.documentElement.dataset.readingSize;
      delete document.documentElement.dataset.readingAppearance;
    };
  }, [size, appearance]);

  return <details className="reading-tools">
    <summary>{labels.title}<span aria-hidden="true"> +</span></summary>
    <div className="reading-tools__body">
      <fieldset><legend>{labels.size}</legend><div className="reading-tools__choices">
        {["standard", "large"].map(value => <button key={value} type="button"
          aria-pressed={size === value} onClick={() => setSize(value)}>
          {labels[value as "standard" | "large"]}</button>)}
      </div></fieldset>
      <fieldset><legend>{labels.appearance}</legend><div className="reading-tools__choices">
        {["system", "light", "dark"].map(value => <button key={value} type="button"
          aria-pressed={appearance === value} onClick={() => setAppearance(value)}>
          {labels[value as "system" | "light" | "dark"]}</button>)}
      </div></fieldset>
      {sections.length > 0 && <nav aria-label={labels.outline} className="reading-tools__outline">
        <p>{labels.outline}</p><ol>{sections.map(section => <li key={section.id}>
          <a href={`#${encodeURIComponent(section.id)}`}>{section.title}</a>
        </li>)}</ol>
      </nav>}
    </div>
  </details>;
}
