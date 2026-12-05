// A PostCSS plugin for engines without flex gap (Chrome < 84: a Samsung TV of 2020 runs Chromium 69). For every rule
// that gives a flex box a gap it writes margins doing the same, scoped under html.no-flexgap — the class the client
// sets when the engine lacks flex gap (src/polyfills.ts), so newer engines never see them.
//
// A rule's display, direction and wrap come from its own declarations or else from other rules for the same element
// (the same selector, the same without its .mode-…/.theme-… context, or its BEM block without the --modifier); a box
// said nowhere is taken for a flex row. Grid boxes are left alone: grid gap is old.
// The children's margin-*: auto (pushing the rest aside) is set again over the margins, so it keeps working.
import type { AtRule, Plugin, Root, Rule } from 'postcss'

type Box = { display?: string; direction?: string; wrap?: string }

// splits on top-level separators: commas between selectors, spaces between values (not inside parentheses)
function split(s: string, sep: RegExp): string[] {
  const out: string[] = []
  let depth = 0, cur = ''
  for (const ch of s) {
    if (ch === '(') depth++
    if (ch === ')') depth--
    if (depth === 0 && sep.test(ch)) { if (cur.trim()) out.push(cur.trim()); cur = ''; continue }
    cur += ch
  }
  if (cur.trim()) out.push(cur.trim())
  return out
}

// the classes the client puts on <html> (platform.ts and others): a selector led by them names the same element
const HTML = /^(html)?(\.(mode-|theme-|no-|bg-|side-)[\w-]+|\.(kbd|pointer|radio-on|live-on)\b|:not\([^)]*\))+(?=\s)/
// the same element without the context classes on <html> (".mode-desktop .topbar" → ".topbar")
const bare = (sel: string) => sel.replace(HTML, '').trim()
// the selector under html.no-flexgap: joined to an <html> compound that leads it, else a descendant of it
const scoped = (sel: string) => {
  const m = sel.match(HTML)
  return m ? m[0] + '.no-flexgap' + sel.slice(m[0].length) : '.no-flexgap ' + sel
}
const last = (sel: string) => split(sel, /\s/).pop() || sel

export function flexGapFallback(): Plugin {
  return {
    postcssPlugin: 'flex-gap-fallback',
    OnceExit(root: Root, { Rule: R }) {
      // what each selector says about its box, wherever it says it
      const boxes = new Map<string, Box>()
      const note = (sel: string, prop: string, value: string) => {
        const b = boxes.get(sel) || {}
        if (prop === 'display' && !b.display) b.display = value
        if (prop === 'flex-direction' && !b.direction) b.direction = value
        if (prop === 'flex-wrap' && !b.wrap) b.wrap = value
        if (prop === 'flex-flow') for (const v of value.split(/\s+/)) {
          if (/^(row|column)/.test(v) && !b.direction) b.direction = v
          if (/wrap/.test(v) && !b.wrap) b.wrap = v
        }
        boxes.set(sel, b)
      }
      root.walkRules((rule) => {
        if (inKeyframes(rule)) return
        for (const sel of split(rule.selector, /,/)) rule.walkDecls(/^(display|flex-direction|flex-wrap|flex-flow)$/, (d) => note(sel, d.prop, d.value))
      })
      const lookup = (sel: string, own: Box): Box => {
        const out = { ...own }
        for (const s of [sel, bare(sel), last(bare(sel)), last(bare(sel)).replace(/--[\w-]+/g, '')]) {
          const b = boxes.get(s)
          if (!b) continue
          out.display ??= b.display
          out.direction ??= b.direction
          out.wrap ??= b.wrap
        }
        // a box said nowhere to be a grid is a flex row: an extra class on one (.card__facts-list on a .row__list)
        out.display ??= 'flex'
        return out
      }

      const autos: { rule: Rule; props: string[] }[] = []
      root.walkRules((rule) => {
        if (inKeyframes(rule) || rule.selector.includes('no-flexgap')) return
        let rowGap = '', colGap = ''
        const own: Box = {}
        const autoProps: string[] = []
        rule.walkDecls((d) => {
          const v = d.value.trim()
          if (d.prop === 'gap') { const [r, c] = split(v, /\s/); rowGap = r; colGap = c ?? r }
          if (d.prop === 'row-gap') rowGap = v
          if (d.prop === 'column-gap') colGap = v
          if (d.prop === 'display') own.display = v
          if (d.prop === 'flex-direction') own.direction = v
          if (d.prop === 'flex-wrap') own.wrap = v
          if (/^margin-(left|right|top|bottom)$/.test(d.prop) && v === 'auto') autoProps.push(d.prop)
        })
        if (autoProps.length) autos.push({ rule, props: autoProps })
        if (!rowGap && !colGap) return
        const zero = (v: string) => !v || /^0(\.0*)?([a-z%]*)?$/.test(v)
        const extra: Rule[] = []
        for (const sel of split(rule.selector, /,/)) {
          const box = lookup(sel, own)
          if (!box.display || !/flex/.test(box.display)) continue
          const column = /^column/.test(box.direction || '')
          const reverse = /reverse/.test(box.direction || '')
          const wrap = /^wrap/.test(box.wrap || '')
          const main = column ? colOf(reverse) : rowOf(reverse)
          const mainGap = column ? rowGap : colGap
          const crossGap = column ? colGap : rowGap
          const scope = scoped(sel)
          if (!zero(mainGap)) extra.push(new R({ selector: `${scope} > :not(:last-child)`, nodes: [], source: rule.source }).append({ prop: main, value: mainGap, source: rule.source }))
          if (wrap && !zero(crossGap)) extra.push(new R({ selector: `${scope} > *`, nodes: [], source: rule.source }).append({ prop: column ? 'margin-right' : 'margin-bottom', value: crossGap, source: rule.source }))
        }
        let at: Rule = rule
        for (const e of extra) { at.after(e); at = e }
      })
      // margin-*: auto said again, above the margins (an id in :not() outweighs any of their class selectors)
      for (const { rule, props } of autos) {
        const sels = split(rule.selector, /,/).filter((s) => !s.includes('::'))
        if (!sels.length) continue
        const sel = sels.map((s) => `${scoped(s)}:not(#no-flexgap)`).join(', ')
        rule.after(new R({ selector: sel, nodes: [], source: rule.source }).append(...props.map((p) => ({ prop: p, value: 'auto', source: rule.source }))))
      }
    },
  }
}
flexGapFallback.postcss = true as const

const rowOf = (reverse: boolean) => (reverse ? 'margin-left' : 'margin-right')
const colOf = (reverse: boolean) => (reverse ? 'margin-top' : 'margin-bottom')

function inKeyframes(rule: Rule): boolean {
  for (let p = rule.parent; p; p = p.parent as typeof p) if (p.type === 'atrule' && /keyframes/.test((p as AtRule).name)) return true
  return false
}
