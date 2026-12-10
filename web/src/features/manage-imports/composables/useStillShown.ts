import { onScopeDispose } from 'vue'

// useStillShown tells whether the tile that sent an import is still shown. Each tile is
// its vehicle's (ImportSources keys them on it), and an import outlives the tile it was
// sent from once another vehicle is shown: its end then reports nothing and moves no
// focus, since the tile of the vehicle shown holds a toggle of the same ID.
export function useStillShown() {
  let shown = true
  onScopeDispose(() => {
    shown = false
  })
  return () => shown
}
