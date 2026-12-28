import assert from "node:assert/strict"
import test from "node:test"
import { buildOcrReviewLedger } from "../src/ocr-review.js"

// Every glossary surface is at least two characters: single-character normalize calls then come
// only from line folding, which is what the call-count test below isolates.
const glossary = ["剣術 = Kiếm thuật", "盾牌 = Khiên bài\n@alias thuẫn bài", "槍術 = Thương thuật"].join("\n")

function ocrBox(id, text, confidence) {
  return { id, text, ocrRawText: text, ocrConfidence: confidence, x: 0.1, y: 0.1, w: 0.2, h: 0.1 }
}

const pages = [
  {
    id: "p1",
    name: "01.png",
    boxes: [
      ocrBox("b1", "cầm剣術 xông lên", 50),
      ocrBox("b2", "giơ盾牌 che chắn", 60),
      ocrBox("b3", "dùng槍術 đâm tới", 90),
      ocrBox("b4", "không khớp gì", 55),
      ocrBox("b5", "mờ chưa đọc", undefined),
    ],
  },
]

test("ledger counts every matching box but displays only the capped rows, in order", () => {
  const ledger = buildOcrReviewLedger(pages, { glossary, limit: 2 })
  assert.equal(ledger.counts.total, 5)
  assert.equal(ledger.counts.totalBoxes, 5)
  assert.equal(ledger.counts.lowConfidence, 3)
  assert.equal(ledger.counts.unknownConfidence, 1)
  assert.equal(ledger.counts.missingOrder, 0)
  assert.equal(ledger.truncated, true)
  assert.deepEqual(ledger.items.map((item) => item.boxId), ["b1", "b2"])
  assert.deepEqual(ledger.items[0].suggestions, [
    { source: "剣術", target: "Kiếm thuật", matchedForm: "剣術", kind: "glossary" },
  ])
  assert.deepEqual(ledger.items[1].suggestions, [
    { source: "盾牌", target: "Khiên bài", matchedForm: "盾牌", kind: "glossary" },
  ])

  // A cap above the row count shows everything and reports no truncation.
  const full = buildOcrReviewLedger(pages, { glossary, limit: 100 })
  assert.equal(full.counts.total, 5)
  assert.equal(full.truncated, false)
  assert.deepEqual(full.items.map((item) => item.boxId), ["b1", "b2", "b3", "b4", "b5"])
  assert.deepEqual(full.items[3].suggestions, [])
})

test("ledger filter caps the displayed matches while counts describe the whole scan", () => {
  const ledger = buildOcrReviewLedger(pages, { glossary, filter: "low-confidence", limit: 2 })
  assert.equal(ledger.counts.total, 3)
  assert.equal(ledger.truncated, true)
  assert.deepEqual(ledger.items.map((item) => item.boxId), ["b1", "b2"])
  assert.equal(ledger.counts.lowConfidence, 3)
  assert.equal(ledger.counts.unknownConfidence, 1)
})

test("ledger resolves glossary suggestions only for the rows it displays", () => {
  // Folding normalises a line one character at a time while every other normalisation on this
  // path (surface keys, NFC clean-up) treats whole strings, so single-character normalize calls
  // count exactly the line folds: one per displayed row, none for rows hidden by the cap.
  const original = String.prototype.normalize
  let singleCharCalls = 0
  String.prototype.normalize = function (...args) {
    if (this.length === 1) singleCharCalls++
    return original.apply(this, args)
  }
  let ledger
  try {
    ledger = buildOcrReviewLedger(pages, { glossary, limit: 2 })
  } finally {
    String.prototype.normalize = original
  }
  const displayedLength = "cầm剣術 xông lên".length + "giơ盾牌 che chắn".length
  assert.equal(singleCharCalls, displayedLength)
  assert.equal(ledger.items.length, 2)
  assert.equal(ledger.counts.total, 5)
})
