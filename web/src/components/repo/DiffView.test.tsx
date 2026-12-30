import { describe, expect, it } from 'vitest'
import { parseUnifiedDiff } from './DiffView'

const patch = `diff --git a/a.txt b/a.txt
index 1111111..2222222 100644
--- a/a.txt
+++ b/a.txt
@@ -1,2 +1,2 @@
 hello
-world
+gitol
diff --git a/img.png b/img.png
new file mode 100644
index 0000000..3333333
Binary files /dev/null and b/img.png differ
`

describe('parseUnifiedDiff', () => {
  it('splits files and assigns line numbers', () => {
    const blocks = parseUnifiedDiff(patch)
    expect(blocks).toHaveLength(2)
    expect(blocks[0].filePath).toBe('a.txt')
    const del = blocks[0].lines.find((l) => l.type === 'del')
    const add = blocks[0].lines.find((l) => l.type === 'add')
    const ctx = blocks[0].lines.find((l) => l.type === 'ctx' && l.text === 'hello')
    expect(del).toMatchObject({ text: 'world', oldNo: 2 })
    expect(add).toMatchObject({ text: 'gitol', newNo: 2 })
    expect(ctx).toMatchObject({ oldNo: 1, newNo: 1 })
    expect(blocks[1].filePath).toBe('img.png')
    expect(blocks[1].binary).toBe(true)
  })

  it('returns empty for empty patches', () => {
    expect(parseUnifiedDiff('')).toEqual([])
  })
})
