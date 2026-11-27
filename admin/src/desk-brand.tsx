// The Pressprout mark is a P drawn as a seedling: the stem, a leaf for the
// bowl and a seed leaf at the base. Small sizes drop the vein so it stays legible.
export function BrandMark({size = 28}: {size?: number}) {
  return <svg className="ps-brand-mark" viewBox="0 0 48 48" width={size} height={size} aria-hidden="true" focusable="false">
    <path className="ps-brand-leaf" d="M17 9.5C26.5 6 35 7 41 13C37 23.5 27.5 29 17 28.5Z"/>
    <path className="ps-brand-stem" d="M17 11V39" strokeWidth={size > 24 ? 6 : 6.5}/>
    <path className="ps-brand-leaf" d="M17 37C13.5 31 9 29.5 5 30C5.5 35 10 38.5 17 37.8Z"/>
    {size > 24 && <path className="ps-brand-vein" d="M21 21C26.5 19 31.5 16.6 35.6 13.6"/>}
  </svg>;
}

// The wordmark is styled lowercase; the text stays "Pressprout" for assistive
// technology and copying.
export function Brand() {
  return <div className="ps-brand">
    <BrandMark/>
    <span className="ps-wordmark">Pres<span>sprout</span></span>
  </div>;
}
