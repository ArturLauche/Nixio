// Project-scoped translation memory (Nixio #63).
//
// A pair is keyed by the source text plus the context that produced it: the language pair, the
// glossary version and the page/style of the box it came from. Two levels of matching exist:
// "exact" (same text after whitespace and Unicode normalization) and "near" (same text after
// folding case, punctuation and Vietnamese diacritics, or above the similarity threshold).
//
// Only an exact, human-reviewed pair is applied on its own. A near match is a suggestion because
// folding diacritics turns "ma" and "má" into the same key, and a machine pair is never trusted
// silently: it is offered, then approved by the user, and only then reused without a provider.

export const translationMemoryVersion = 1
export const translationMemoryEntryLimit = 4000
// Below this similarity a near match is not worth showing and the provider answers instead.
export const translationMemoryFuzzyThreshold = 0.8
// How much a machine pair is discounted against a reviewed one with the same similarity.
const machineWeight = 0.8
// Similarity reported for a match that only differs in case, punctuation or diacritics.
const foldedSimilarity = 0.95
const sourceLimit = 400
const targetLimit = 400

const isText = (value) => typeof value === "string"
const round = (value) => Math.round(value * 1000) / 1000

// Two texts whose whitespace layout and Unicode composition differ are the same line: a provider
// answer and the OCR line it came from routinely disagree on both.
export function normalizeSourceText(value) {
  return String(value ?? "").normalize("NFC").replace(/\s+/gu, " ").trim()
}

// The line a box is translated from. Once the pipeline has translated a box, its on-screen text is
// the target and the source survives only in the stamp the run left behind; sending the on-screen
// text again would ask the provider to translate the translation. A box without a stamp (typed,
// OCR or script-placed text), or one whose text was edited afterwards (a retyped or freshly pasted
// line), is its own source.
export function sourceTextOf(box) {
  const stamp = box?.translationStamp
  if (stamp && typeof stamp.source === "string" && stamp.source.trim() && box.text === stamp.output) return stamp.source
  return box?.text
}

// The comparison key: case, whitespace, punctuation, symbols and diacritics are all removed, so
// "Đã hiểu!" and "da hieu" fold together. Vietnamese "đ" has no Unicode decomposition, hence the
// explicit swap. A folded key is only ever used to *offer* a pair, never to apply one.
export function foldSourceText(value) {
  return String(value ?? "")
    .normalize("NFD")
    .replace(/\p{M}+/gu, "")
    .replace(/[đĐ]/g, "d")
    .normalize("NFC")
    .toLowerCase()
    .replace(/[\p{P}\p{S}\s]+/gu, "")
}

function bigramProfile(text) {
  const counts = new Map()
  for (let index = 0; index < text.length - 1; index++) {
    const gram = text.slice(index, index + 2)
    counts.set(gram, (counts.get(gram) ?? 0) + 1)
  }
  const total = Math.max(0, text.length - 1)
  return { counts, total }
}

// Dice coefficient over two bigram profiles: script-agnostic, so a Vietnamese line and a Japanese
// line are scored the same way and no tokenizer is needed.
function diceFromProfiles(left, right) {
  if (!left.total || !right.total) return 0
  let shared = 0
  for (const [gram, count] of left.counts) shared += Math.min(count, right.counts.get(gram) ?? 0)
  return round((2 * shared) / (left.total + right.total))
}

// An entry's text never changes after it is created, so its comparison keys and its bigram profile
// are computed once. The panel matches on every render and a chapter can hold thousands of pairs,
// which is why this is a per-object cache rather than a field of the persisted record.
const entryKeys = new WeakMap()

function keysOf(entry) {
  const cached = entryKeys.get(entry)
  if (cached) return cached
  const sourceKey = normalizeSourceText(entry.source)
  const record = { sourceKey, foldKey: foldSourceText(entry.source), profile: null }
  entryKeys.set(entry, record)
  return record
}

function profileOf(keys) {
  if (!keys.profile) keys.profile = bigramProfile(keys.foldKey)
  return keys.profile
}

// Lookup indexes, keyed on the memory object. Only fields that never change after creation are
// indexed — languages, glossary key, source and fold keys, bigram length — while everything
// mutable (reviewed, hits, updatedAt, page, style, target) is read live off the entry during a
// lookup, so approving or reusing a pair never stalen the index. Structural changes maintain the
// index in place: `insertEntry` only appends and `pruneTranslationMemory` only splices, and both
// preserve the relative order of the entries that remain, so `positions` (one sequence number per
// entry, in array order) stays valid without a rebuild. A change made out of band is caught by the
// reference-and-length check in `indexFor`, which rebuilds. The 4000-entry contract cap bounds the
// cache, and the WeakMap lets a discarded memory take its index with it. Like `entryKeys` above,
// the index trusts that an entry's source text is immutable and that the entries array only
// changes through the helpers in this module.
const lookupIndexes = new WeakMap()

// Key parts are length-prefixed so two different field tuples can never collide on a separator
// that appears inside a value.
const keyPart = (value) => {
  const text = String(value)
  return text.length + ":" + text
}

const scopeKeyOf = (sourceLanguage, targetLanguage, glossaryKey) =>
  keyPart(sourceLanguage) + keyPart(targetLanguage) + keyPart(glossaryKey)

// Per-entry index keys, derived once, so both a rebuild and an incremental update cost one
// WeakMap lookup per entry instead of re-deriving strings.
const entryIndexKeys = new WeakMap()

function indexKeysOf(entry) {
  const cached = entryIndexKeys.get(entry)
  if (cached) return cached
  const keys = keysOf(entry)
  const record = {
    scopeKey: scopeKeyOf(entry.sourceLanguage, entry.targetLanguage, entry.glossaryKey),
    // The previous-series tier matches the glossary prefix rather than the full key, and only ever
    // on the exact source key. `reviewed` is deliberately not part of the key: approval flips it in
    // place, and the lookup checks it live.
    seriesKey: scopeKeyOf(entry.sourceLanguage, entry.targetLanguage, entry.glossaryKey.split(":")[0]) + keyPart(keys.sourceKey),
    // profileOf(keys).total is exactly max(0, foldKey.length - 1); reading it off the length keeps
    // the build from constructing a bigram map for entries that may never be Dice-scored.
    total: Math.max(0, keys.foldKey.length - 1),
  }
  entryIndexKeys.set(entry, record)
  return record
}

// The cached index is maintained only while it matches the array it was built from; a cache that
// already lagged behind the array is dropped so the next lookup rebuilds instead of reading
// half-updated buckets.
function validLookupIndex(memory) {
  const index = lookupIndexes.get(memory)
  return index && index.entries === memory.entries && index.size === memory.entries.length ? index : null
}

function newScopedIndex() {
  return { bySource: new Map(), byFold: new Map(), byLength: new Map(), maxLength: 0 }
}

function pushBucket(map, key, entry) {
  const bucket = map.get(key)
  if (bucket) bucket.push(entry)
  else map.set(key, [entry])
}

function removeBucket(map, key, entry) {
  const bucket = map.get(key)
  if (!bucket) return
  const at = bucket.indexOf(entry)
  if (at < 0) return
  bucket.splice(at, 1)
  if (!bucket.length) map.delete(key)
}

// Adds one entry to every bucket its keys imply; shared by the build and the incremental update so
// the two can never drift apart.
function indexEntry(scopes, series, entry) {
  const keys = keysOf(entry)
  const indexKeys = indexKeysOf(entry)
  let scoped = scopes.get(indexKeys.scopeKey)
  if (!scoped) {
    scoped = newScopedIndex()
    scopes.set(indexKeys.scopeKey, scoped)
  }
  pushBucket(scoped.bySource, keys.sourceKey, entry)
  pushBucket(scoped.byFold, keys.foldKey, entry)
  if (indexKeys.total > 0) {
    pushBucket(scoped.byLength, indexKeys.total, entry)
    if (indexKeys.total > scoped.maxLength) scoped.maxLength = indexKeys.total
  }
  pushBucket(series, indexKeys.seriesKey, entry)
}

// Appends take the next sequence number and splices drop the evicted entry, so the sequence order
// keeps matching the array order that tie-breaking relies on.
function addToLookupIndex(index, memory, entry) {
  indexEntry(index.scopes, index.series, entry)
  if (!index.positions.has(entry)) index.positions.set(entry, index.nextSeq++)
  index.size = memory.entries.length
}

function removeFromLookupIndex(index, memory, entry) {
  const keys = keysOf(entry)
  const indexKeys = indexKeysOf(entry)
  const scoped = index.scopes.get(indexKeys.scopeKey)
  if (scoped) {
    removeBucket(scoped.bySource, keys.sourceKey, entry)
    removeBucket(scoped.byFold, keys.foldKey, entry)
    if (indexKeys.total > 0) removeBucket(scoped.byLength, indexKeys.total, entry)
    // maxLength is deliberately left high: it only widens the length scan, which stays correct.
    if (!scoped.bySource.size && !scoped.byFold.size && !scoped.byLength.size) index.scopes.delete(indexKeys.scopeKey)
  }
  removeBucket(index.series, indexKeys.seriesKey, entry)
  index.positions.delete(entry)
  index.size = memory.entries.length
}

// The glossary's meaning lives in its structure, not only in its letters: folding punctuation away
// made "A = B" and "AB" share a key, so a pair reviewed against a term that was later deleted kept
// being applied. Each line keeps its separator split and its directives, term order stays irrelevant,
// and only case, spacing and diacritics are folded. An unparsable line is kept as its own marker so
// deleting the separator still starts a new version.
function canonicalGlossary(glossary) {
  const terms = []
  let current = null
  for (const rawLine of String(glossary ?? "").split(/\r?\n/)) {
    const line = rawLine.trim()
    if (!line || line.startsWith("#") || line.startsWith("//")) continue
    const directive = line.match(/^@(\p{L}+)(?:\s+(.*))?$/u)
    if (directive) {
      const marker = "@" + foldSourceText(directive[1]) + ":" + foldSourceText(directive[2] ?? "")
      if (current) current.push(marker)
      else terms.push([marker])
      continue
    }
    const separator = line.includes("=") ? "=" : line.includes("->") ? "->" : line.includes(":") ? ":" : ""
    const index = separator ? line.indexOf(separator) : -1
    const source = index < 0 ? "" : foldSourceText(line.slice(0, index))
    const target = index < 0 ? "" : foldSourceText(line.slice(index + separator.length))
    if (!source || !target) {
      terms.push([`invalid:${foldSourceText(line)}`])
      current = null
      continue
    }
    current = [source, target]
    terms.push(current)
  }
  return terms.map((term) => term.join("\u0001")).sort().join("\u0002")
}

// FNV-1a over the canonical glossary: reformatting the list keeps the memory valid, while adding,
// changing or deleting a term starts a new glossary version, exactly like the translation signature.
export function glossaryVersion(glossary) {
  const canonical = canonicalGlossary(glossary)
  let hash = 0x811c9dc5
  for (let index = 0; index < canonical.length; index++) {
    hash ^= canonical.codePointAt(index)
    hash = Math.imul(hash, 0x01000193) >>> 0
  }
  return hash.toString(16)
}

export function translationMemoryScope(settings) {
  return {
    sourceLanguage: String(settings?.source ?? ""),
    targetLanguage: String(settings?.target ?? ""),
    glossaryKey: glossaryVersion(settings?.glossary ?? "") +
      (settings?.seriesRevision ? ":" + settings.seriesRevision + ":" + (settings.seriesSelection ?? "") : ""),
  }
}

// The part of a box that identifies it: the same line set in a different font or size is a
// different box, so a match that also agrees on style wins a tie.
export function boxStyleSignature(box) {
  const size = Number.isFinite(box?.size) ? Math.round(box.size) : ""
  return [box?.font ?? "", size, box?.align ?? ""].join("|")
}

const sameScope = (entry, scope) =>
  entry.sourceLanguage === scope.sourceLanguage &&
  entry.targetLanguage === scope.targetLanguage &&
  entry.glossaryKey === scope.glossaryKey

const normalizeTargetText = (value) => String(value ?? "").replace(/\r\n?/g, "\n").trim()

function entryId(scope, sourceKey) {
  const seed = [scope.sourceLanguage, scope.targetLanguage, scope.glossaryKey, sourceKey].join("\u0001")
  let hash = 0x811c9dc5
  for (let index = 0; index < seed.length; index++) {
    hash ^= seed.codePointAt(index)
    hash = Math.imul(hash, 0x01000193) >>> 0
  }
  return "tm-" + hash.toString(36) + "-" + sourceKey.length.toString(36)
}

// Persistence guard for one entry. Returns the cleaned record or null, so `src/project.js` decides
// what an invalid entry means for the file it is reading.
export function validateTranslationMemoryEntry(entry) {
  if (!entry || typeof entry !== "object") return null
  const {
    id, source, target, sourceLanguage, targetLanguage,
    glossaryKey: version, page = "", style = "", reviewed = false,
    confidence, hits = 0, createdAt = 0, updatedAt = 0,
  } = entry
  if (!isText(id) || !id || id.length > 64) return null
  if (!isText(source) || !normalizeSourceText(source) || source.length > sourceLimit) return null
  if (!isText(target) || !normalizeTargetText(target) || target.length > targetLimit) return null
  if (!isText(sourceLanguage) || !isText(targetLanguage) || sourceLanguage.length > 40 || targetLanguage.length > 40) return null
  if (!isText(version) || !version || version.length > 32) return null
  if (!isText(page) || page.length > 200) return null
  if (!isText(style) || style.length > 120) return null
  if (typeof reviewed !== "boolean") return null
  if (!Number.isFinite(confidence) || confidence < 0 || confidence > 1) return null
  if (!Number.isInteger(hits) || hits < 0) return null
  if (!Number.isInteger(createdAt) || createdAt < 0) return null
  if (!Number.isInteger(updatedAt) || updatedAt < 0) return null
  return {
    id, source: normalizeSourceText(source), target: normalizeTargetText(target),
    sourceLanguage, targetLanguage, glossaryKey: version, page, style, reviewed,
    confidence: round(confidence), hits, createdAt, updatedAt,
  }
}

// Lenient counterpart of the guard above: a record from storage keeps every valid entry and drops
// the rest, so one corrupt row cannot cost the whole memory.
export function sanitizeTranslationMemory(memory) {
  const entries = []
  for (const entry of Array.isArray(memory?.entries) ? memory.entries : []) {
    const valid = validateTranslationMemoryEntry(entry)
    if (valid) entries.push(valid)
  }
  return { version: translationMemoryVersion, entries }
}

const emptyMemory = () => ({ version: translationMemoryVersion, entries: [] })

function insertEntry(memory, entry) {
  const index = validLookupIndex(memory)
  memory.entries.push(entry)
  if (index) addToLookupIndex(index, memory, entry)
  else lookupIndexes.delete(memory)
  pruneTranslationMemory(memory)
  return entry
}

// The store is bounded: the oldest machine pairs go first, because they are the cheapest to lose. A
// reviewed pair is only evicted when nothing else is left — the manifest refuses more than the limit,
// so failing to trim would turn every later save into an invalid-project error.
export function pruneTranslationMemory(memory, limit = translationMemoryEntryLimit) {
  let evicted = 0
  while (memory.entries.length > limit) {
    let oldest = -1
    for (const [index, candidate] of memory.entries.entries()) {
      if (candidate.reviewed) continue
      if (oldest < 0 || candidate.updatedAt < memory.entries[oldest].updatedAt) oldest = index
    }
    // Every remaining pair was reviewed: drop the least recently touched one to keep the cap.
    if (oldest < 0) {
      oldest = 0
      for (const [index, candidate] of memory.entries.entries()) {
        if (candidate.updatedAt < memory.entries[oldest].updatedAt) oldest = index
      }
    }
    // Validity is checked before the splice: a cache that already lagged behind the array is
    // dropped rather than patched, so the next lookup rebuilds it from the real entries.
    const lookupIndex = validLookupIndex(memory)
    const [dropped] = memory.entries.splice(oldest, 1)
    if (lookupIndex) removeFromLookupIndex(lookupIndex, memory, dropped)
    else lookupIndexes.delete(memory)
    evicted++
  }
  if (evicted) {
    // A session counter, not project data: non-enumerable, so snapshots and manifests never save it.
    Object.defineProperty(memory, "evicted", {
      value: (memory.evicted ?? 0) + evicted,
      configurable: true,
      enumerable: false,
    })
  }
  return evicted
}

// Records the pair the provider produced, or the pair a human confirmed when `reviewed` is set.
// A reviewed pair is never replaced by a machine answer for the same source: the human one wins.
export function recordTranslation(memory, pair, context = {}, options = {}) {
  const { scope = translationMemoryScope({}), page = "", style = "" } = context
  const now = Number.isInteger(options.now) ? options.now : Date.now()
  const reviewed = options.reviewed === true
  const source = normalizeSourceText(pair?.source)
  const target = normalizeTargetText(pair?.target)
  if (!source || !target || source.length > sourceLimit || target.length > targetLimit) return { entry: null, changed: false }
  const confidence = reviewed ? 1 : Number.isFinite(options.confidence) ? Math.min(1, Math.max(0, options.confidence)) : 0.6
  const existing = memory.entries.find((entry) => sameScope(entry, scope) && keysOf(entry).sourceKey === source)
  if (existing) {
    if (existing.reviewed && !reviewed) return { entry: existing, changed: false }
    const changed = existing.target !== target || existing.confidence !== round(confidence) || existing.reviewed !== reviewed
    existing.target = target
    existing.reviewed = reviewed || existing.reviewed
    existing.confidence = round(confidence)
    existing.updatedAt = changed ? now : existing.updatedAt
    if (page && !existing.page) existing.page = page
    if (style && !existing.style) existing.style = style
    return { entry: existing, changed }
  }
  const entry = insertEntry(memory, {
    id: entryId(scope, source), source, target,
    sourceLanguage: scope.sourceLanguage, targetLanguage: scope.targetLanguage, glossaryKey: scope.glossaryKey,
    page, style, reviewed, confidence: round(confidence), hits: 0, createdAt: now, updatedAt: now,
  })
  return { entry, changed: true }
}

export function approveTranslationMemoryEntry(memory, id, options = {}) {
  const now = Number.isInteger(options.now) ? options.now : Date.now()
  const entry = memory.entries.find((candidate) => candidate.id === id)
  if (!entry) return { entry: null, changed: false }
  if (entry.reviewed && entry.confidence === 1) return { entry, changed: false }
  entry.reviewed = true
  entry.confidence = 1
  entry.updatedAt = now
  return { entry, changed: true }
}

function betterMatch(candidate, best) {
  if (candidate.score !== best.score) return candidate.score > best.score
  if (candidate.reviewed !== best.reviewed) return candidate.reviewed
  if (candidate.pageMatch !== best.pageMatch) return candidate.pageMatch
  if (candidate.styleMatch !== best.styleMatch) return candidate.styleMatch
  if (candidate.entry.hits !== best.entry.hits) return candidate.entry.hits > best.entry.hits
  return candidate.entry.updatedAt > best.entry.updatedAt
}

// Candidates from different tiers can tie on every key above: a folded pair and a previous-series
// pair both score 0.95, and a Dice profile identical to the query's scores 1 like an exact pair.
// The linear scan resolved such ties by array order — the first entry seen won — while the index
// visits buckets in tier order, so the array position becomes the explicit final key and the same
// entry keeps winning.
function compareCandidates(candidate, best, positions) {
  if (betterMatch(candidate, best)) return 1
  if (betterMatch(best, candidate)) return -1
  return positions.get(best.entry) - positions.get(candidate.entry)
}

// Session-only diagnostic, like the `evicted` counter: how many stored entries the last lookup or
// plan opened. Tests pin it far below the entry cap so the indexed lookup cannot silently degrade
// back into a full scan; nothing persists it.
let lookupVisits = 0

export function translationMemoryLookupVisits() {
  return lookupVisits
}

function buildLookupIndex(entries) {
  const scopes = new Map()
  const series = new Map()
  const positions = new Map()
  for (const [position, entry] of entries.entries()) {
    // The first position wins, matching the scan, which met a repeated reference earliest.
    if (!positions.has(entry)) positions.set(entry, position)
    indexEntry(scopes, series, entry)
  }
  return { entries, size: entries.length, scopes, series, positions, nextSeq: entries.length }
}

// The cached index is served while the entries array is the same object at the same length; the
// mutation helpers keep that length in sync as they maintain the index, and anything that changed
// the array out of band fails the check and rebuilds here.
function indexFor(memory) {
  const entries = Array.isArray(memory?.entries) ? memory.entries : []
  const cached = memory && typeof memory === "object" ? lookupIndexes.get(memory) : undefined
  if (cached && cached.entries === entries && cached.size === entries.length) return cached
  const built = buildLookupIndex(entries)
  if (memory && typeof memory === "object") lookupIndexes.set(memory, built)
  return built
}

// The fuzzy tier's pre-filter keeps an entry only when 2·min(q, e) / (q + e) >= threshold over the
// bigram totals q (query) and e (entry), which holds exactly for e in [t·q/(2−t), q·(2−t)/t]. The
// range is widened by one on both sides: float rounding at an exact boundary must not drop a
// feasible entry, and the per-entry pre-filter still runs unchanged, so a wider range only costs a
// comparison. A non-positive threshold never pre-filters, so every length is feasible then.
function feasibleTotals(queryTotal, threshold, maxTotal) {
  let lo = 1
  let hi = maxTotal
  if (threshold > 0) {
    lo = Math.max(1, Math.ceil((threshold * queryTotal) / (2 - threshold)) - 1)
    hi = Math.min(maxTotal, Math.floor((queryTotal * (2 - threshold)) / threshold) + 1)
  }
  return lo <= hi ? [lo, hi] : null
}

// Best pair for one source line against a built index, or null when nothing is close enough for the
// provider to be spared (or for the user to be offered a suggestion). Each entry is opened in at
// most one tier — the same tier the linear scan assigned it — and every mutable field is read live
// off the entry, so the candidate objects are built exactly as the scan built them.
function lookupInIndex(index, query = {}, options = {}) {
  const threshold = Number.isFinite(options.threshold) ? options.threshold : translationMemoryFuzzyThreshold
  const text = normalizeSourceText(query.text)
  if (!text) return null
  const scope = query.scope ?? translationMemoryScope({})
  const folded = foldSourceText(text)
  const profile = bigramProfile(folded)
  const scoped = index.scopes.get(scopeKeyOf(scope.sourceLanguage, scope.targetLanguage, scope.glossaryKey))
  let best = null
  const consider = (entry, kind, similarity) => {
    const candidate = {
      kind,
      entry,
      similarity,
      // A machine pair is worth less than a reviewed one with the same text similarity, which is
      // what makes an approved pair outrank a machine pair in one comparison.
      score: round(similarity * (entry.reviewed ? 1 : machineWeight)),
      reviewed: entry.reviewed,
      pageMatch: Boolean(query.page && entry.page && entry.page === query.page),
      styleMatch: Boolean(query.style && entry.style && entry.style === query.style),
      autoApplicable: kind === "exact" && entry.reviewed,
    }
    if (!best || compareCandidates(candidate, best, index.positions) > 0) best = candidate
  }
  for (const entry of scoped?.bySource.get(text) ?? []) {
    lookupVisits++
    consider(entry, "exact", 1)
  }
  // Previous series: same languages and glossary prefix, the exact source key, a reviewed pair.
  const seriesKey = scopeKeyOf(scope.sourceLanguage, scope.targetLanguage, scope.glossaryKey.split(":")[0]) + keyPart(text)
  for (const entry of index.series.get(seriesKey) ?? []) {
    lookupVisits++
    // A current-scope entry in this bucket is an exact-tier match, not a previous-series one.
    if (sameScope(entry, scope) || !entry.reviewed) continue
    consider(entry, "near", foldedSimilarity)
  }
  for (const entry of scoped?.byFold.get(folded) ?? []) {
    lookupVisits++
    // The exact source key outranks the folded tier, as in the scan's if/else-if chain.
    if (keysOf(entry).sourceKey === text) continue
    consider(entry, "near", foldedSimilarity)
  }
  if (scoped && profile.total > 0) {
    const range = feasibleTotals(profile.total, threshold, scoped.maxLength)
    if (range) {
      for (let total = range[0]; total <= range[1]; total++) {
        for (const entry of scoped.byLength.get(total) ?? []) {
          lookupVisits++
          // Exact and folded keys were already scored by their own tiers above; the scan reached
          // Dice only for entries that matched neither.
          const keys = keysOf(entry)
          if (keys.sourceKey === text || keys.foldKey === folded) continue
          const other = profileOf(keys)
          // Dice is at most 2·min/(sum), so a pair of very different lengths is skipped before the
          // expensive comparison — the same pre-filter the scan applied.
          if ((2 * Math.min(profile.total, other.total)) / (profile.total + other.total) < threshold) continue
          const similarity = diceFromProfiles(profile, other)
          if (similarity >= threshold) consider(entry, "near", similarity)
        }
      }
    }
  }
  return best
}

// Best pair for one source line, or null when nothing is close enough for the provider to be spared
// (or for the user to be offered a suggestion).
export function lookupTranslation(memory, query = {}, options = {}) {
  lookupVisits = 0
  return lookupInIndex(indexFor(memory), query, options)
}

// Splits a page's boxes into the pairs the memory can apply on its own, the near matches it can
// offer, and the boxes that still need the provider.
export function planBoxTranslations(memory, boxes, context = {}, options = {}) {
  lookupVisits = 0
  // One index per plan, not per box: every box on a page plans against the same store.
  const index = indexFor(memory)
  const hits = []
  const suggestions = []
  const pending = []
  for (const box of Array.isArray(boxes) ? boxes : []) {
    const style = boxStyleSignature(box)
    // The memory is keyed on source lines, so a box that already shows its translation is looked
    // up by the line it was translated from.
    const source = normalizeSourceText(sourceTextOf(box))
    const match = lookupInIndex(index, { text: source, scope: context.scope, page: context.page, style }, options)
    if (!match) {
      pending.push(box)
      continue
    }
    const item = {
      box, boxId: box.id, style,
      source,
      target: match.entry.target,
      entry: match.entry, kind: match.kind,
      score: match.score, similarity: match.similarity, reviewed: match.reviewed,
    }
    if (match.autoApplicable) hits.push(item)
    else {
      suggestions.push(item)
      pending.push(box)
    }
  }
  return { hits, suggestions, pending }
}

// Writes the targets of a plan (or of the pairs a user just accepted) into their boxes.
export function applyTranslationMemoryMatches(matches) {
  let applied = 0
  for (const match of Array.isArray(matches) ? matches : []) {
    if (!match?.box || !match.target) continue
    match.box.text = match.target
    if (match.entry) match.entry.hits += 1
    applied++
  }
  return applied
}

// A user accepting a suggestion validates that pair: an exact match approves the pair already stored
// for that wording, and a near match records the box's own wording as a reviewed entry instead of
// flipping the entry it happened to match.
export function acceptTranslationSuggestions(memory, suggestions, context = {}, options = {}) {
  const accepted = []
  for (const suggestion of Array.isArray(suggestions) ? suggestions : []) {
    if (!suggestion?.target) continue
    if (suggestion.kind === "exact" && suggestion.entry) {
      const approved = approveTranslationMemoryEntry(memory, suggestion.entry.id, options)
      if (approved.entry) accepted.push({ entry: approved.entry, boxId: suggestion.boxId, target: suggestion.target })
      continue
    }
    const style = suggestion.style ?? context.style ?? ""
    const { entry } = recordTranslation(memory, { source: suggestion.source, target: suggestion.target },
      { scope: context.scope, page: context.page ?? "", style }, { ...options, reviewed: true })
    if (entry) accepted.push({ entry, boxId: suggestion.boxId, target: suggestion.target })
  }
  return accepted
}

export function translationMemorySummary(memory, scope) {
  const entries = (memory?.entries ?? []).filter((entry) => sameScope(entry, scope ?? translationMemoryScope({})))
  return {
    total: entries.length,
    reviewed: entries.filter((entry) => entry.reviewed).length,
    machine: entries.filter((entry) => !entry.reviewed).length,
  }
}

// Searches translation memory entries by source or target query (exact, folded/Dice near match, or
// substring) with bounded results and real match metadata; never fabricates confidence scores.
export function searchTranslationMemory(
  memory,
  { query = "", scope = null, reviewedOnly = false, allScopes = false, limit = 15 } = {},
) {
  const entries = Array.isArray(memory?.entries) ? memory.entries : []
  const max = Math.max(1, Math.min(20, Math.round(Number(limit) || 15)))
  const rawQuery = normalizeSourceText(query)
  const foldQuery = foldSourceText(rawQuery)
  const queryProfile = foldQuery.length >= 2 ? bigramProfile(foldQuery) : null
  const matches = []
  for (const entry of entries) {
    if (reviewedOnly && !entry.reviewed) continue
    if (!allScopes && scope && !sameScope(entry, scope)) continue
    if (!rawQuery) {
      matches.push({ entry, matchKind: "list", similarity: null, rank: entry.reviewed ? 2 : 1 })
      continue
    }
    const keys = keysOf(entry)
    const targetFold = foldSourceText(entry.target)
    if (keys.sourceKey === rawQuery) {
      matches.push({ entry, matchKind: "exact", similarity: 1, rank: 100 + (entry.reviewed ? 10 : 0) })
      continue
    }
    if (foldQuery && keys.foldKey === foldQuery) {
      matches.push({ entry, matchKind: "near", similarity: foldedSimilarity, rank: 85 + (entry.reviewed ? 10 : 0) })
      continue
    }
    if (foldQuery && (keys.foldKey.includes(foldQuery) || targetFold.includes(foldQuery))) {
      matches.push({ entry, matchKind: "substring", similarity: null, rank: 70 + (entry.reviewed ? 10 : 0) })
      continue
    }
    if (queryProfile && keys.foldKey.length >= 2) {
      const similarity = diceFromProfiles(queryProfile, profileOf(keys))
      if (similarity >= translationMemoryFuzzyThreshold) {
        matches.push({ entry, matchKind: "near", similarity, rank: Math.round(similarity * 60) + (entry.reviewed ? 10 : 0) })
      }
    }
  }
  matches.sort((a, b) =>
    b.rank - a.rank
    || (b.entry.hits ?? 0) - (a.entry.hits ?? 0)
    || (b.entry.updatedAt ?? 0) - (a.entry.updatedAt ?? 0),
  )
  return {
    totalMatched: matches.length,
    totalStored: entries.length,
    results: matches.slice(0, max).map(({ entry, matchKind, similarity }) => ({
      id: entry.id,
      source: entry.source,
      target: entry.target,
      sourceLanguage: entry.sourceLanguage,
      targetLanguage: entry.targetLanguage,
      reviewed: entry.reviewed,
      hits: entry.hits,
      page: entry.page,
      style: entry.style,
      matchKind,
      ...(similarity !== null && { similarity }),
    })),
  }
}

// The editor holds one store per project. `revision` lets the panel skip recomputing a plan it has
// already shown, and `replace` is how opening a project hands over the pairs saved in its manifest.
export function createTranslationMemoryStore(initial) {
  let memory = initial === undefined ? emptyMemory() : sanitizeTranslationMemory(initial)
  let revision = 0
  const touch = () => {
    revision++
  }
  return {
    get revision() {
      return revision
    },
    get size() {
      return memory.entries.length
    },
    get evicted() {
      return memory.evicted ?? 0
    },
    memory() {
      return memory
    },
    snapshot() {
      return { version: translationMemoryVersion, entries: memory.entries.map((entry) => ({ ...entry })) }
    },
    replace(next) {
      memory = next === undefined ? emptyMemory() : sanitizeTranslationMemory(next)
      touch()
    },
    clear() {
      memory = emptyMemory()
      touch()
    },
    lookup(query, options) {
      return lookupTranslation(memory, query, options)
    },
    search(options) {
      return searchTranslationMemory(memory, options)
    },
    plan(boxes, context, options) {
      return planBoxTranslations(memory, boxes, context, options)
    },
    record(pair, context, options) {
      const result = recordTranslation(memory, pair, context, options)
      if (result.changed) touch()
      return result.entry
    },
    approve(id, options) {
      const result = approveTranslationMemoryEntry(memory, id, options)
      if (result.changed) touch()
      return result.entry
    },
    accept(suggestions, context, options) {
      const accepted = acceptTranslationSuggestions(memory, suggestions, context, options)
      if (accepted.length) touch()
      return accepted
    },
    apply(matches) {
      return applyTranslationMemoryMatches(matches)
    },
    summary(scope) {
      return translationMemorySummary(memory, scope)
    },
  }
}
