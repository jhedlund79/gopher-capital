import { fireEvent, render, screen } from '@testing-library/react'
import { afterEach, expect, it } from 'vitest'

import { PageTabs } from './PageTabs'

afterEach(() => { window.location.hash = '' })

const tabs = [
  { value: 'one', label: 'One', content: <p>first</p> },
  { value: 'two', label: 'Two', content: <input aria-label="draft" />, keep: true },
]

it('opens the tab in the address and falls back to the first for an unknown one', () => {
  window.location.hash = '#/settings?tab=nope'
  const { unmount } = render(<PageTabs tabs={tabs} />)
  expect(screen.getByRole('tab', { name: 'One' })).toHaveAttribute('aria-selected', 'true')
  unmount()
  window.location.hash = '#/settings?tab=two'
  render(<PageTabs tabs={tabs} />)
  expect(screen.getByRole('tab', { name: 'Two' })).toHaveAttribute('aria-selected', 'true')
})

it('puts the open tab in the address and keeps a half-edited form', async () => {
  window.location.hash = '#/settings?tab=two'
  render(<PageTabs tabs={tabs} />)
  fireEvent.change(screen.getByLabelText('draft'), { target: { value: 'half done' } })
  fireEvent.mouseDown(screen.getByRole('tab', { name: 'One' }))
  expect(await screen.findByText('first')).toBeInTheDocument()
  expect(window.location.hash).toBe('#/settings?tab=one')
  expect(screen.getByLabelText('draft')).toHaveValue('half done')
})
