import test from "node:test"
import assert from "node:assert/strict"
import { setupModelBar } from "../src/controllers/model-bar.js"
import { llmProfilesStorageKey } from "../src/llm-profiles.js"
function fixture({ fail = false, stored = [] } = {}) {
  const elements = new Map()
  const storage = { getItem: () => JSON.stringify(stored), setItem(key, value) {
    assert.equal(key, llmProfilesStorageKey)
    if (fail) throw Error("quota")
    stored = JSON.parse(value)
  } }
  const byId = id => {
    if (!elements.has(id)) elements.set(id, { value: "", hidden: false, dataset: {}, textContent: "", options: [],
      replaceChildren(...xs) { this.options = xs }, dispatchEvent(event) { if (event.type === "change") this.onchange?.() }, focus() {} })
    return elements.get(id)
  }
  byId("translation-provider").options = ["gemini","openai","anthropic","chatgpt"].map(value => ({value,textContent:value}))
  byId("translation-provider").value = "anthropic"
  byId("llm-base-url").value = "http://localhost:11434/v1"
  byId("llm-model").value = "qwen"
  for (const k of ["gemini-key", "llm-key", "anthropic-key"]) byId(k+"-actions").hidden = true
  const bar = setupModelBar({byId,t:k=>k,storage,doc:{createElement:()=>({})}})
  function fill(name="Local", url="http://localhost:1234/v1", model="local-model", key="") {
    byId("chat-profile-name").value = name
    byId("chat-profile-url").value = url
    byId("chat-profile-model").value = model
    byId("chat-profile-key").value = key
  }
  const submit = id => byId(id).onsubmit({preventDefault(){}})
  return {byId,bar,storage,fill,submit,stored:()=>stored}
}
test("all live providers stay distinct, model and effort controls remain composer-owned", () => {
  const {byId,bar} = fixture()
  assert.equal(byId("chat-provider").value,"anthropic")
  for (const name of ["chatgpt","gemini","openai","anthropic"]) {
    byId("chat-provider").value = name
    byId("chat-provider").onchange()
    assert.equal(byId("translation-provider").value,name)
    bar.refresh()
    assert.equal(byId("chat-provider").value,name)
    assert.equal(byId("chat-key-open").hidden,name==="chatgpt")
  }
  byId("translation-provider").value="gemini"
  bar.refresh()
  assert.equal(byId("chat-provider").value,"gemini")
})
test("profiles update authoritative fields and never persist credentials", async () => {
  const {byId,bar,fill,submit,stored} = fixture()
  byId("chat-profile-add").onclick()
  fill("Local","http://localhost:1234/v1","local-model","secret")
  await submit("chat-profile-form")
  assert.equal(byId("translation-provider").value,"openai")
  assert.equal(byId("llm-base-url").value,"http://localhost:1234/v1")
  assert.equal(byId("llm-model").value,"local-model")
  assert.equal(byId("llm-key").value,"secret")
  assert.equal(byId("chat-profile-key").value,"")
  assert.equal(bar.profiles().length,1)
  assert.ok(!JSON.stringify(stored()).includes("secret"))
  byId("chat-profile-edit").onclick()
  byId("chat-profile-delete").onclick()
  assert.equal(bar.profiles().length,0)
  assert.equal(byId("llm-key").value,"secret")
})
test("storage refusal keeps session profile across refresh and reports persistence failure", async () => {
  const {byId,bar,fill,submit} = fixture({fail:true})
  byId("chat-profile-add").onclick()
  fill()
  await submit("chat-profile-form")
  bar.refresh()
  assert.equal(bar.profiles().length,1)
  assert.equal(byId("chat-provider").value,"profile:"+bar.profiles()[0].id)
  assert.equal(byId("chat-provider-status").textContent,"model.profile.sessionOnly")
})
test("key editor clears secret on provider change and cannot bind to wrong endpoint", async () => {
  const {byId,bar,submit} = fixture()
  byId("chat-key-open").onclick()
  byId("chat-key-value").value="anthropic-secret"
  byId("translation-provider").value="openai"
  bar.refresh()
  assert.equal(byId("chat-key-value").value,"")
  await submit("chat-key-form")
  assert.equal(byId("llm-key").value,"")
  assert.equal(byId("anthropic-key").value,"")
})
test("vault save uses existing credential action and propagates refusal without storing key", async () => {
  const {byId,submit,stored} = fixture()
  byId("anthropic-key-actions").hidden=false
  byId("anthropic-key-save").onclick=async()=> {
    assert.equal(byId("anthropic-key").value,"secret")
    byId("anthropic-key").value=""
    return {ok:false}
  }
  byId("chat-key-open").onclick()
  byId("chat-key-value").value="secret"
  await submit("chat-key-form")
  assert.equal(byId("chat-key-value").value,"")
  assert.equal(byId("chat-provider-status").textContent,"model.profile.keyFailed")
  assert.ok(!JSON.stringify(stored()).includes("secret"))
})
