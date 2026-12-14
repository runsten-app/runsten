// pictureFit frames the car of a vendor's picture in a box: the vendors leave margins of
// their own around it (Tesla's configurator wide ones, Volvo's almost none), so that the
// same box would show one car small and the other large. It reads the picture's pixels
// (rgba, width by height), finds the car (the pixels not transparent), and returns how
// much to enlarge the picture shown whole in the box (object-fit: contain) and how far to
// move it, as fractions of the box, so that the car fills the box but for a margin, never
// cut. null when the picture is empty, or opaque (a photo on its own ground): a white car
// on white could not be told from it, and would be enlarged past the box.
export interface PictureFit {
  scale: number
  // The move, as a share of the box's width and height (CSS translate in %, / 100).
  x: number
  y: number
}

// The share of the box the car may take at most, either way.
const fill = 0.94
// Never enlarged more than this: a picture so small would only blur.
const maxScale = 3

export function pictureFit(
  data: Uint8ClampedArray,
  width: number,
  height: number,
  boxAspect: number,
): PictureFit | null {
  if (width <= 0 || height <= 0) return null
  const at = (i: number) => data[i] ?? 0
  // A picture with no transparent pixel is shown as it is.
  let opaque = true
  for (let i = 3; i < data.length; i += 4) {
    if (at(i) < 250) {
      opaque = false
      break
    }
  }
  if (opaque) return null
  let x0 = width
  let y0 = height
  let x1 = -1
  let y1 = -1
  for (let y = 0; y < height; y++) {
    for (let x = 0; x < width; x++) {
      const i = (y * width + x) * 4
      if (at(i + 3) <= 16) continue
      if (x < x0) x0 = x
      if (x > x1) x1 = x
      if (y < y0) y0 = y
      if (y > y1) y1 = y
    }
  }
  if (x1 < 0) return null
  // The picture shown whole in the box: its share of the box's width and height.
  const aspect = width / height
  const cw = aspect > boxAspect ? 1 : aspect / boxAspect
  const ch = aspect > boxAspect ? boxAspect / aspect : 1
  // The car's bounds, as shares of the box.
  const left = (1 - cw) / 2 + (x0 / width) * cw
  const right = (1 - cw) / 2 + ((x1 + 1) / width) * cw
  const top = (1 - ch) / 2 + (y0 / height) * ch
  const bottom = (1 - ch) / 2 + ((y1 + 1) / height) * ch
  const scale = Math.min(fill / (right - left), fill / (bottom - top), maxScale)
  // A car that fills the box already stays as the picture has it.
  if (scale <= 1) return { scale: 1, x: 0, y: 0 }
  return {
    scale,
    x: (0.5 - (left + right) / 2) * scale,
    y: (0.5 - (top + bottom) / 2) * scale,
  }
}
