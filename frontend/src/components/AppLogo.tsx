import type { ComponentProps } from 'react'

// The Gopher Capital logo: a close-up of Jason's gopher art, made by
// scripts/gen-icons.py. Decorative, because the app name is always next to it.
export function AppLogo(props: Omit<ComponentProps<'img'>, 'src' | 'alt'>) {
  return <img src="/icons/gopher-face-96.png" alt="" {...props} />
}
