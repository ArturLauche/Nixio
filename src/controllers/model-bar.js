// Lightweight chat provider/profile controls. The existing composer owns model and effort,
// and the Settings provider/credential fields remain the authoritative selection and vault path.
import { buildLlmProfile, llmProfilesStorageKey, matchLlmProfile, sanitizeLlmProfiles } from "../llm-profiles.js"

const prefix = "profile:"
const keyFields = { gemini: "gemini-key", openai: "llm-key", anthropic: "anthropic-key" }
export function setupModelBar({ byId, t, storage, doc = globalThis.document }) {
  try { storage ??= globalThis.localStorage } catch {}
  let profiles = []
  try { profiles = sanitizeLlmProfiles(JSON.parse(storage?.getItem(llmProfilesStorageKey) || "[]")) } catch {}
  let editingId = null
  let optionSignature = ""
  let credentialScope = null
  let pending = false
  const el = byId
  const select = el("chat-provider")
  const provider = el("translation-provider")
  const form = el("chat-profile-form")
  const keyForm = el("chat-key-form")
  const profileKey = el("chat-profile-key")
  const keyInput = el("chat-key-value")
  function current() {
    return { provider: provider.value, baseUrl: el("llm-base-url").value.trim(), llmModel: el("llm-model").value.trim() }
  }
  function scope() {
    const c = current()
    return JSON.stringify([c.provider, c.provider === "openai" ? c.baseUrl : ""])
  }
  function commit(id, value) {
    const field = el(id)
    if (field.value === value) return
    field.value = value
    field.dispatchEvent(new Event("change", { bubbles: true }))
  }
  function applyProfile(p) {
    commit("translation-provider", "openai")
    commit("llm-base-url", p.baseUrl)
    commit("llm-model", p.model)
  }
  function option(value, label) {
    const o = doc.createElement("option")
    o.value = value
    o.textContent = label
    return o
  }
  function status(id, message, error = false) {
    const item = el(id)
    item.textContent = message
    item.dataset.error = String(error)
    item.hidden = !message
  }
  function persist() {
    try {
      if (!storage) throw new Error("storage")
      storage.setItem(llmProfilesStorageKey, JSON.stringify(profiles))
      status("chat-provider-status", "")
      return true
    } catch {
      status("chat-provider-status", t("model.profile.sessionOnly"), true)
      return false
    }
  }
  function closeKey() {
    keyInput.value = ""
    keyForm.hidden = true
    credentialScope = null
  }
  function closeProfile() {
    profileKey.value = ""
    form.hidden = true
    editingId = null
  }
  function refresh() {
    const c = current()
    const options = [...provider.options].map(o => [o.value, o.textContent])
    const signature = JSON.stringify([options, profiles.map(p => [p.id, p.name])])
    if (signature !== optionSignature) {
      optionSignature = signature
      select.replaceChildren(...options.map(([v, label]) => option(v, label)), ...profiles.map(p => option(prefix + p.id, p.name)))
    }
    const matched = c.provider === "openai" ? matchLlmProfile(profiles, c) : null
    select.value = matched ? prefix + matched.id : c.provider
    el("chat-profile-edit").hidden = c.provider !== "openai"
    el("chat-key-open").hidden = !Object.hasOwn(keyFields, c.provider)
    el("chat-key-settings").hidden = c.provider !== "chatgpt"
    if (credentialScope !== null && credentialScope !== scope()) closeKey()
  }
  function openProfile(p = null, manual = false) {
    if (pending) return
    closeKey()
    editingId = p?.id ?? null
    const c = current()
    el("chat-profile-name").value = p?.name ?? ""
    el("chat-profile-url").value = p?.baseUrl ?? (manual ? c.baseUrl : "http://localhost:11434/v1")
    el("chat-profile-model").value = p?.model ?? (manual ? c.llmModel : "")
    profileKey.value = ""
    el("chat-profile-delete").hidden = !editingId
    status("chat-profile-error", "")
    form.hidden = false
    el("chat-profile-name").focus()
  }
  // Never copy a key back from the authoritative field. Save via the configured provider's own
  // vault binding, which clears the desktop field before IPC. Browser credentials remain session-only.
  async function saveKey(id, value) {
    const field = el(id)
    field.value = value
    if (el(id + "-actions").hidden) return { ok: true }
    return await el(id + "-save").onclick()
  }
  select.onchange = () => {
    const value = select.value
    closeKey()
    closeProfile()
    if (value.startsWith(prefix)) {
      const p = profiles.find(p => prefix + p.id === value)
      if (p) applyProfile(p)
    } else if ([...provider.options].some(o => o.value === value)) {
      commit("translation-provider", value)
    }
    refresh()
  }
  el("chat-profile-add").onclick = () => openProfile()
  el("chat-profile-edit").onclick = () => openProfile(matchLlmProfile(profiles, current()), true)
  el("chat-profile-cancel").onclick = closeProfile
  el("chat-profile-delete").onclick = () => {
    if (!editingId || pending) return
    profiles = profiles.filter(p => p.id !== editingId)
    persist()
    closeProfile()
    refresh()
  }
  form.onsubmit = async event => {
    event.preventDefault()
    if (pending) return
    let p
    try {
      p = buildLlmProfile({
        id: editingId, name: el("chat-profile-name").value,
        baseUrl: el("chat-profile-url").value, model: el("chat-profile-model").value,
      }, profiles)
    } catch {
      status("chat-profile-error", t("model.profile.invalid"), true)
      return
    }
    pending = true
    const value = profileKey.value
    profileKey.value = ""
    try {
      profiles = editingId ? profiles.map(old => old.id === editingId ? p : old) : [...profiles, p]
      persist()
      applyProfile(p)
      closeProfile()
      if (value) {
        const result = await saveKey("llm-key", value)
        if (!result?.ok || result.superseded) status("chat-provider-status", t("model.profile.keyFailed"), true)
      }
    } catch {
      status("chat-provider-status", t("model.profile.keyFailed"), true)
    } finally { pending = false; refresh() }
  }
  el("chat-key-open").onclick = () => {
    if (pending) return
    closeProfile()
    credentialScope = scope()
    keyInput.value = ""
    status("chat-key-error", "")
    keyForm.hidden = false
    keyInput.focus()
  }
  el("chat-key-cancel").onclick = closeKey
  keyForm.onsubmit = async event => {
    event.preventDefault()
    if (pending || credentialScope !== scope()) { closeKey(); return }
    const id = keyFields[current().provider]
    const value = keyInput.value
    closeKey()
    if (!id || !value.trim()) return
    pending = true
    try {
      const result = await saveKey(id, value)
      status("chat-provider-status", result?.ok && !result.superseded ? t("model.profile.keySaved") : t("model.profile.keyFailed"), !result?.ok || result.superseded)
    } catch { status("chat-provider-status", t("model.profile.keyFailed"), true) }
    finally { pending = false; refresh() }
  }
  refresh()
  return { refresh, profiles: () => [...profiles] }
}
