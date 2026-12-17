// The server's own name and logo (an admin's, Settings → Администрирование → Название и логотип; the server puts them into the page as
// window.KG_BRAND — modules/web/brand.go). Nothing set: KinoGo and its own logo.
import { useEffect, useState } from 'preact/hooks'

export interface Brand {
  name: string
  logo: string // the image's address; '' — the built-in logo
}

export const productName = 'KinoGo'
const builtInMark = '/icon-192.png'

let current: Brand = { name: productName, logo: '', ...((window as { KG_BRAND?: Partial<Brand> }).KG_BRAND || {}) }

export const brand = (): Brand => current

// brandMark: the logo's address for an <img>
export const brandMark = (b: Brand = current) => b.logo || builtInMark

// setBrand: an admin saved it — the page shows it at once (the server serves it from now on)
export function setBrand(b: Brand) {
  current = { name: b.name || productName, logo: b.logo || '' }
  document.title = current.name
  window.dispatchEvent(new Event('kg-brand'))
}

export function useBrand(): Brand {
  const [b, set] = useState(current)
  useEffect(() => {
    const again = () => set(current)
    window.addEventListener('kg-brand', again)
    return () => window.removeEventListener('kg-brand', again)
  }, [])
  return b
}

// BrandName: the name as the header draws it — KinoGo's own with its orange «Go», any other plain
export function BrandName() {
  const b = useBrand()
  return b.name === productName ? <>Kino<b>Go</b></> : <>{b.name}</>
}

// BrandLogo: the logo and the name, as the menu and the login screen show them
export function BrandLogo() {
  const b = useBrand()
  return (
    <div class="side__logo">
      <img class={'side__mark' + (b.logo ? ' side__mark--own' : '')} src={brandMark(b)} alt="" />
      <span class={'side__label brand' + (b.name === productName ? '' : ' brand--own')}><BrandName /></span>
    </div>
  )
}

export function BrandMark() {
  const b = useBrand()
  return <img class={'side__mark' + (b.logo ? ' side__mark--own' : '')} src={brandMark(b)} alt="" />
}
