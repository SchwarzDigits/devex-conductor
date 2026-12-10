import type { ProjectInfo } from '../types'

export type MentionKind = 'project' | 'file'

export interface MentionTrigger {
  kind: MentionKind
  query: string
  start: number
  end: number
}

const BOUNDARY_CHARS = new Set(['(', '[', '"', "'", '`'])

function isBoundaryPrefix(text: string, idx: number): boolean {
  if (idx === 0) return true
  const prev = text[idx - 1]
  return /\s/.test(prev) || BOUNDARY_CHARS.has(prev)
}

export function detectMentionTrigger(text: string, caretPos: number): MentionTrigger | null {
  if (caretPos < 1 || caretPos > text.length) return null

  // Walk backwards from caretPos until whitespace or a trigger character.
  let i = caretPos - 1
  while (i >= 0) {
    const ch = text[i]
    if (/\s/.test(ch)) {
      return null
    }
    if (ch === '#' || ch === '@') {
      if (!isBoundaryPrefix(text, i)) {
        return null
      }
      // Never trigger on Markdown headings like "##".
      if (ch === '#' && i + 1 < text.length && text[i + 1] === '#') {
        return null
      }
      const query = text.slice(i + 1, caretPos)
      return {
        kind: ch === '#' ? 'project' : 'file',
        query,
        start: i,
        end: caretPos,
      }
    }
    i--
  }
  return null
}

function fuzzySubsequenceScore(candidate: string, query: string): number | null {
  const c = candidate.toLowerCase()
  const q = query.toLowerCase()
  if (!q) return 0

  let qi = 0
  let score = 0
  let consecutive = 0
  for (let ci = 0; ci < c.length && qi < q.length; ci++) {
    if (c[ci] === q[qi]) {
      consecutive++
      score += 1 + consecutive * 2
      if (ci === 0 || c[ci - 1] === '/' || c[ci - 1] === '-' || c[ci - 1] === '_') {
        score += 5
      }
      qi++
    } else {
      consecutive = 0
    }
  }
  return qi === q.length ? score : null
}

export function filterMentionProjects(
  projects: ProjectInfo[],
  excludeProjectId: string,
  query: string,
  limit = 50,
): ProjectInfo[] {
  const q = query.trim().toLowerCase()
  const candidates = projects.filter((p) => p.id !== excludeProjectId)

  if (!q) {
    return [...candidates]
      .sort((a, b) => {
        if (Boolean(a.favorite) !== Boolean(b.favorite)) {
          return a.favorite ? -1 : 1
        }
        return (a.name || a.id).localeCompare(b.name || b.id)
      })
      .slice(0, limit)
  }

  const scored: Array<{ project: ProjectInfo; score: number }> = []
  for (const p of candidates) {
    const idLower = p.id.toLowerCase()
    const nameLower = (p.name || '').toLowerCase()
    let best: number | null = null

    if (idLower.startsWith(q)) {
      best = 1000 - idLower.length
    } else if (nameLower.startsWith(q)) {
      best = 900 - nameLower.length
    } else if (idLower.includes(q)) {
      best = 700 - idLower.indexOf(q)
    } else if (nameLower.includes(q)) {
      best = 600 - nameLower.indexOf(q)
    } else {
      const fId = fuzzySubsequenceScore(idLower, q)
      const fName = fuzzySubsequenceScore(nameLower, q)
      if (fId !== null || fName !== null) {
        best = Math.max(fId ?? 0, fName ?? 0)
      }
    }

    if (best !== null) {
      if (p.favorite) best += 25
      scored.push({ project: p, score: best })
    }
  }

  scored.sort((a, b) => {
    if (b.score !== a.score) return b.score - a.score
    return a.project.id.localeCompare(b.project.id)
  })

  return scored.slice(0, limit).map((s) => s.project)
}

export function filterMentionFiles(files: string[], query: string, limit = 50): string[] {
  const q = query.trim().toLowerCase()
  if (!q) {
    return files.slice(0, limit)
  }

  const scored: Array<{ file: string; score: number }> = []
  for (const file of files) {
    const lower = file.toLowerCase()
    const slashIdx = lower.lastIndexOf('/')
    const base = slashIdx >= 0 ? lower.slice(slashIdx + 1) : lower

    let score: number | null = null
    if (base.startsWith(q)) {
      score = 1000 - base.length
    } else if (lower.startsWith(q)) {
      score = 900 - lower.length
    } else if (base.includes(q)) {
      score = 750 - base.indexOf(q)
    } else if (lower.includes(q)) {
      score = 600 - lower.indexOf(q)
    } else {
      const fBase = fuzzySubsequenceScore(base, q)
      const fPath = fuzzySubsequenceScore(lower, q)
      if (fBase !== null || fPath !== null) {
        score = Math.max((fBase ?? 0) + 50, fPath ?? 0)
      }
    }

    if (score !== null) {
      scored.push({ file, score })
    }
  }

  scored.sort((a, b) => {
    if (b.score !== a.score) return b.score - a.score
    return a.file.localeCompare(b.file)
  })

  return scored.slice(0, limit).map((s) => s.file)
}

export function applyMentionReplacement(
  text: string,
  trigger: MentionTrigger,
  insertion: string,
): { text: string; caretPos: number } {
  const prefix = trigger.kind === 'project' ? '#' : '@'
  const token = `${prefix}${insertion} `
  const before = text.slice(0, trigger.start)
  const after = text.slice(trigger.end)
  return {
    text: `${before}${token}${after}`,
    caretPos: before.length + token.length,
  }
}
