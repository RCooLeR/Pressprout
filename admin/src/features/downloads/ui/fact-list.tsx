import type {ReactNode} from "react";

// Label and value pairs for a sidebar box, as a description list. Product-neutral: an
// extraction candidate for @rcooler/react-admin (the WordPress "Publish" box misc rows).

export interface Fact {key: string; term: ReactNode; value: ReactNode}

export function FactList({facts, className}: {facts: readonly Fact[]; className?: string}) {
  return <dl className={className ? `ps-dl-facts ${className}` : "ps-dl-facts"}>
    {facts.map(fact => <div key={fact.key}><dt>{fact.term}</dt><dd>{fact.value}</dd></div>)}
  </dl>;
}
