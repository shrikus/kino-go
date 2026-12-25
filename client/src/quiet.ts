// quiet: when the remote rests — no key for a while. Work nobody waits for (the watched marks' cards at the app's start)
// goes then: done while the viewer walked the rows, it held a TV's frames, and the presses made meanwhile came at once.
let last = 0
window.addEventListener('keydown', () => { last = performance.now() }, true)

// pressed: a key came within the last ms (a page still slides after it)
export const pressed = (ms: number) => !!last && performance.now() - last < ms

export function quiet(ms = 1500): Promise<void> {
  return new Promise((ok) => {
    const look = () => {
      const left = last ? last + ms - performance.now() : 0
      if (left <= 0) ok()
      else setTimeout(look, left + 20)
    }
    look()
  })
}
