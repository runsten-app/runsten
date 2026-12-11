import { onActivated, onDeactivated, onScopeDispose } from 'vue'

// useStillShown tells whether the tile that sent an import is shown. ImportSources keeps
// each vehicle's tiles while another is shown: an import ending then writes its report or
// its error, found on coming back, but moves no focus, which would land in the tile of
// the vehicle shown (its toggle has the same ID). Read after the DOM's update, since the
// vehicle may change in the same tick as the import ends.
export function useStillShown() {
  let shown = true
  onActivated(() => {
    shown = true
  })
  onDeactivated(() => {
    shown = false
  })
  onScopeDispose(() => {
    shown = false
  })
  return () => shown
}
