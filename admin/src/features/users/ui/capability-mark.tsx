// A yes/no cell of a capability matrix: a check mark or a dash, with the answer as text for
// screen readers. Extraction candidate for @rcooler/react-admin.
export function CapabilityMark({allowed, yes, no}: {allowed: boolean; yes: string; no: string}) {
  return allowed
    ? <svg className="ps-capability-yes" viewBox="0 0 24 24" width="18" height="18" role="img" aria-label={yes}>
      <path d="M5 12.5l4.5 4.5L19 7.5" fill="none" stroke="currentColor" strokeWidth="2.2" strokeLinecap="round" strokeLinejoin="round"/>
    </svg>
    : <span className="ps-capability-no"><span aria-hidden="true">–</span><span className="visually-hidden">{no}</span></span>;
}
