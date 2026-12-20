import type { SVGProps } from 'react'

// The MicroTrader AI mark ("Chip chart", Jason's pick): a chip with a rising
// line, drawn in currentColor on a 24 x 24 grid. scripts/gen-icons.py draws the
// favicon and app icons from the same coordinates.
export function AppLogo(props: SVGProps<SVGSVGElement>) {
  return (
    <svg
      viewBox="0 0 24 24"
      fill="none"
      stroke="currentColor"
      strokeLinecap="round"
      strokeLinejoin="round"
      aria-hidden="true"
      {...props}
    >
      <rect x="5" y="5" width="14" height="14" rx="2.5" strokeWidth="1.6" />
      <path d="M9 2v3M15 2v3M9 19v3M15 19v3M2 9h3M2 15h3M19 9h3M19 15h3" strokeWidth="1.6" />
      <path d="M8 15l3-3 2 2 3-4" strokeWidth="1.8" />
    </svg>
  )
}
