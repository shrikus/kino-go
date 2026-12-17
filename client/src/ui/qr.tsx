// QR: a QR code drawn our way — round dots, rounded corner eyes, the KinoGo mark in the middle (the highest error
// correction keeps it readable with the middle covered). The encoding is uqr's (MIT).
import { encode } from 'uqr'
import { brandMark } from '../brand'

export function QR({ text, size = 280 }: { text: string; size?: number }) {
  const qr = encode(text, { ecc: 'H', border: 0 })
  const n = qr.size
  const pad = 2 // the quiet zone, in modules
  const total = n + pad * 2
  // the middle left for the mark: an odd number of modules, about a fifth of the side
  let hole = Math.round(n * 0.22)
  if (hole % 2 === 0) hole++
  const h0 = (n - hole) / 2
  const inHole = (x: number, y: number) => x >= h0 && x < h0 + hole && y >= h0 && y < h0 + hole
  const eyes = [[0, 0], [n - 7, 0], [0, n - 7]]
  const inEye = (x: number, y: number) => eyes.some(([ex, ey]) => x >= ex && x < ex + 7 && y >= ey && y < ey + 7)
  const dots: preact.JSX.Element[] = []
  for (let y = 0; y < n; y++) {
    for (let x = 0; x < n; x++) {
      if (!qr.data[y][x] || inEye(x, y) || inHole(x, y)) continue
      dots.push(<circle key={x + '_' + y} cx={x + pad + 0.5} cy={y + pad + 0.5} r={0.44} />)
    }
  }
  const ink = '#0e1014'
  return (
    <svg class="qr" viewBox={`0 0 ${total} ${total}`} width={size} height={size} role="img" aria-label="QR-код">
      <rect width={total} height={total} rx={2.2} fill="#fff" />
      <g fill={ink}>{dots}</g>
      {eyes.map(([ex, ey]) => (
        <g key={ex + '_' + ey}>
          <rect x={ex + pad + 0.5} y={ey + pad + 0.5} width={6} height={6} rx={1.9} fill="none" stroke={ink} stroke-width={1} />
          <rect x={ex + pad + 2} y={ey + pad + 2} width={3} height={3} rx={0.9} fill={ink} />
        </g>
      ))}
      <rect x={h0 + pad + 0.3} y={h0 + pad + 0.3} width={hole - 0.6} height={hole - 0.6} rx={hole * 0.22} fill="#fff" />
      <image href={brandMark()} x={h0 + pad + 0.8} y={h0 + pad + 0.8} width={hole - 1.6} height={hole - 1.6}
        clip-path="inset(0 round 22%)" />
    </svg>
  )
}
