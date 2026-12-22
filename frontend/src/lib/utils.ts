import { clsx, type ClassValue } from 'clsx'
import { twMerge } from 'tailwind-merge'

export function cn(...inputs: ClassValue[]) {
  return twMerge(clsx(inputs))
}

/** Throws msg unless ok: form checks. */
export const need = (ok: boolean, msg: string) => {
  if (!ok) throw new Error(msg)
}
