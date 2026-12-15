import { describe, expect, it } from 'vitest'
import { pictureFit } from '@/entities/vehicle/model/pictureFit'

// A picture of width by height pixels, transparent but for the rectangle given, opaque.
function picture(
  width: number,
  height: number,
  car: { x0: number; y0: number; x1: number; y1: number },
  ground: [number, number, number, number] = [0, 0, 0, 0],
): Uint8ClampedArray {
  const data = new Uint8ClampedArray(width * height * 4)
  for (let y = 0; y < height; y++) {
    for (let x = 0; x < width; x++) {
      const i = (y * width + x) * 4
      const inside = x >= car.x0 && x <= car.x1 && y >= car.y0 && y <= car.y1
      data.set(inside ? [20, 40, 120, 255] : ground, i)
    }
  }
  return data
}

describe('pictureFit', () => {
  it('enlarges a car with wide margins until it fills the box, centred', () => {
    // A 200×100 picture in a 2:1 box, the car the middle half of it either way.
    const fit = pictureFit(picture(200, 100, { x0: 50, y0: 25, x1: 149, y1: 74 }), 200, 100, 2)
    expect(fit?.scale).toBeCloseTo(1.88)
    expect(fit?.x).toBeCloseTo(0)
    expect(fit?.y).toBeCloseTo(0)
  })

  it('moves a car off centre back to the middle of the box', () => {
    // The car in the picture's left half, its top quarter.
    const fit = pictureFit(picture(200, 100, { x0: 0, y0: 0, x1: 99, y1: 24 }), 200, 100, 2)
    // Width-bound: 0.94 / 0.5. Its centre, at a quarter of the width and an eighth of the
    // height, comes to the middle.
    expect(fit?.scale).toBeCloseTo(1.88)
    expect(fit?.x).toBeCloseTo(0.25 * 1.88)
    expect(fit?.y).toBeCloseTo(0.375 * 1.88)
  })

  it('reckons with a picture narrower than the box, shown whole within it', () => {
    // A 16:9 picture in a 2:1 box takes 8/9 of its width; the car is all of the picture's
    // width and a third of its height: width-bound, at 0.94 / (8/9).
    const fit = pictureFit(picture(160, 90, { x0: 0, y0: 30, x1: 159, y1: 59 }), 160, 90, 2)
    expect(fit?.scale).toBeCloseTo(0.94 / (8 / 9))
    expect(fit?.x).toBeCloseTo(0)
  })

  it('leaves a car that fills the box already as it is', () => {
    // Its last row transparent: the picture has a transparent ground.
    expect(pictureFit(picture(200, 100, { x0: 0, y0: 0, x1: 199, y1: 98 }), 200, 100, 2)).toEqual({
      scale: 1,
      x: 0,
      y: 0,
    })
  })

  it('never enlarges beyond three times', () => {
    const fit = pictureFit(picture(200, 100, { x0: 98, y0: 48, x1: 101, y1: 51 }), 200, 100, 2)
    expect(fit?.scale).toBe(3)
  })

  it('leaves an opaque picture as it is: a white car on white is not told from its ground', () => {
    const fit = pictureFit(
      picture(200, 100, { x0: 50, y0: 25, x1: 149, y1: 74 }, [255, 255, 255, 255]),
      200,
      100,
      2,
    )
    expect(fit).toBeNull()
  })

  it('gives nothing for an empty picture', () => {
    expect(pictureFit(new Uint8ClampedArray(200 * 100 * 4), 200, 100, 2)).toBeNull()
    expect(pictureFit(new Uint8ClampedArray(0), 0, 0, 2)).toBeNull()
  })
})
