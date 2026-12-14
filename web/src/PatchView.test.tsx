import { render } from '@testing-library/react'
import { lineKind, PatchView } from './PatchView'

describe('lineKind', () => {
  it('separates file headers from added and removed lines', () => {
    for (const line of ['diff --git a/x b/x', 'index 1..2', 'new file mode 100644', 'deleted file mode 100644', '--- a/x', '+++ b/x', 'similarity index 90%', 'rename from a', 'old mode 1', 'new mode 2']) {
      expect(lineKind(line)).toBe('meta')
    }
    expect(lineKind('@@ -1,2 +1,2 @@')).toBe('hunk')
    expect(lineKind('+added')).toBe('add')
    expect(lineKind('-removed')).toBe('del')
    expect(lineKind(' context')).toBe('equal')
    expect(lineKind('')).toBe('equal')
  })
})

describe('PatchView', () => {
  it('renders each line with its class, and never as HTML', () => {
    const { container } = render(<PatchView patch={'diff --git a/x b/x\n@@ -1 +1 @@\n-<b>old</b>\n+<img src=x onerror=alert(1)>\n same'} />)
    expect(container.querySelector('.patch-meta')).toBeInTheDocument()
    expect(container.querySelector('.patch-hunk')).toBeInTheDocument()
    expect(container.querySelector('.patch-del')).toHaveTextContent('-<b>old</b>')
    expect(container.querySelector('.patch-add')).toHaveTextContent('+<img src=x onerror=alert(1)>')
    expect(container.querySelector('img')).toBeNull()
    expect(container.querySelector('b')).toBeNull()
  })
})
