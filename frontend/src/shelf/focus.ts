export function focusItem(button: HTMLElement) {
  button.focus({ preventScroll: true })
  button.scrollIntoView?.({ block: 'nearest', inline: 'nearest' })
}

// Use the rendered tracks: both grids reflow with the window, sidebar and cover size.
export function gridTarget(grid: HTMLElement, index: number, key: string): number {
  const header = grid.firstElementChild?.matches('.headings') ? grid.firstElementChild : null
  const offset = header ? 1 : 0
  const last = grid.children.length - offset - 1
  if (last < 0 || key === 'End') return last
  if (key === 'Home') return 0
  if (index < 0) {
    const viewport = grid.closest('.scroll-area') || grid
    const top = header?.getBoundingClientRect().bottom ?? viewport.getBoundingClientRect().top
    for (let i = 0; i <= last; i++) {
      if (grid.children[i + offset].getBoundingClientRect().bottom > top) return i
    }
    return 0
  }
  const tracks = getComputedStyle(grid).gridTemplateColumns
  const columns = tracks && tracks !== 'none' ? tracks.split(' ').length : 1
  const column = index % columns
  if (key === 'ArrowLeft' && column) return index - 1
  if (key === 'ArrowRight' && column + 1 < columns) return Math.min(last, index + 1)
  if (key === 'ArrowUp' && index >= columns) return index - columns
  if (key === 'ArrowDown' && index - column + columns <= last) return Math.min(last, index + columns)
  return index
}
