import assert from "node:assert/strict"
import test from "node:test"
import queue from "../desktop/task-queue.cjs"

test("a failed worker startup rejects the job and leaves the queue usable", async () => {
  const updates = []
  let attempts = 0
  const tasks = new queue.TaskQueue(() => {
    if (++attempts === 1) throw new Error("worker startup failed")
    return { call: async () => "complete", close() {} }
  }, (event) => updates.push(event))
  await assert.rejects(tasks.submit("first", "ocr", {}, new Uint8Array()), /worker startup failed/)
  assert.equal(await tasks.submit("second", "png", {}, new Uint8Array()), "complete")
  assert.deepEqual(updates.map(({ id, state }) => [id, state]), [
    ["first", "queued"], ["first", "error"], ["second", "queued"], ["second", "running"], ["second", "done"],
  ])
})

test("cancelling a queued job never starts it and the next task still runs", async () => {
  const updates = []
  const starts = []
  let release
  const tasks = new queue.TaskQueue(() => ({
    call(operation) {
      starts.push(operation)
      return operation === "first" ? new Promise((resolve) => { release = resolve }) : Promise.resolve(operation)
    },
    close() {},
  }), (event) => updates.push(event))
  const first = tasks.submit("first", "first", {}, new Uint8Array())
  const second = tasks.submit("second", "second", {}, new Uint8Array())
  const rejected = assert.rejects(second, /hủy/)
  assert.equal(tasks.cancel("second"), true)
  release("complete")
  await Promise.all([first, rejected])
  assert.deepEqual(starts, ["first"])
  assert.equal(await tasks.submit("third", "third", {}, new Uint8Array()), "third")
  assert.equal(updates.find((event) => event.id === "second" && event.state === "cancelled").progress, 0)
})

test("active cancellation retires the worker and settles before an unresponsive call completes", { timeout: 1000 }, async () => {
  let releaseActive
  let reportActive
  const updates = []
  let creates = 0
  let closes = 0
  const tasks = new queue.TaskQueue(() => {
    const own = ++creates
    return {
      call(_operation, _options, _data, report) {
        report(25, "step")
        if (own !== 1) return Promise.resolve("next")
        reportActive = report
        return new Promise((resolve) => { releaseActive = resolve })
      },
      close() { closes++ },
    }
  }, (event) => updates.push(event))
  const first = tasks.submit("first", "ocr", {}, new Uint8Array())
  const second = tasks.submit("second", "png", {}, new Uint8Array())
  const rejected = assert.rejects(first, /hủy/)
  assert.equal(tasks.cancel("first"), true)
  assert.equal(tasks.cancel("first"), true)
  assert.equal(closes, 1)
  await rejected
  assert.equal(await second, "next")
  assert.equal(creates, 2)
  const beforeLate = updates.length
  reportActive(75, "stale")
  releaseActive("late")
  await new Promise(setImmediate)
  assert.equal(updates.length, beforeLate)
  assert.deepEqual(updates.filter(({ id }) => id === "first").map(({ state }) => state),
    ["queued", "running", "running", "cancelled"])
  assert.equal(updates.at(-1).state, "done")
  tasks.close()
  assert.equal(closes, 2)
})

test("cancel during the running notification does not invoke a retired worker", async () => {
  let calls = 0
  let closes = 0
  const tasks = new queue.TaskQueue(() => ({
    call: async () => { calls++; return "done" },
    close() { closes++ },
  }), (event) => {
    if (event.id === "a" && event.state === "running") tasks.cancel("a")
  })
  await assert.rejects(tasks.submit("a", "ocr", {}, new Uint8Array()), /hủy/)
  assert.equal(calls, 0)
  assert.equal(closes, 1)
  assert.equal(await tasks.submit("b", "png", {}, new Uint8Array()), "done")
  assert.equal(calls, 1)
})

test("sequential jobs reuse one persistent worker instead of creating one per job", async () => {
  let creates = 0
  let closes = 0
  const tasks = new queue.TaskQueue(() => {
    creates++
    return { call: async (operation) => operation, close() { closes++ } }
  }, () => {})
  assert.equal(await tasks.submit("a", "ocr", {}, new Uint8Array()), "ocr")
  assert.equal(await tasks.submit("b", "png", {}, new Uint8Array()), "png")
  assert.equal(await tasks.submit("c", "preprocess", {}, new Uint8Array()), "preprocess")
  assert.equal(creates, 1)
  assert.equal(closes, 0)
  tasks.close()
  tasks.close()
  assert.equal(closes, 1)
})

test("close() closes the persistent worker and settles active and queued jobs as cancelled", async () => {
  let rejectActive
  let creates = 0
  let closes = 0
  const tasks = new queue.TaskQueue(() => {
    const own = ++creates
    return {
      call: () => own === 1 ? new Promise((_resolve, reject) => { rejectActive = reject }) : Promise.resolve("new session"),
      close() { closes++ },
    }
  }, () => {})
  const active = tasks.submit("a", "ocr", {}, new Uint8Array())
  const queued = tasks.submit("b", "png", {}, new Uint8Array())
  const rejectedActive = assert.rejects(active, /hủy/)
  const rejectedQueued = assert.rejects(queued, /hủy/)
  tasks.close()
  assert.equal(closes, 1)
  await Promise.all([rejectedActive, rejectedQueued])
  assert.equal(await tasks.submit("c", "ocr", {}, new Uint8Array()), "new session")
  rejectActive(new Error("late process exit"))
  await new Promise(setImmediate)
  assert.equal(creates, 2)
  assert.equal(tasks.jobs.size, 0)
})

test("cancelling a queued job leaves the shared worker untouched", async () => {
  let releaseActive
  let creates = 0
  let closes = 0
  const tasks = new queue.TaskQueue(() => {
    creates++
    return {
      call: (operation) => operation === "first"
        ? new Promise((resolve) => { releaseActive = resolve })
        : Promise.resolve(operation),
      close() { closes++ },
    }
  }, () => {})
  const first = tasks.submit("first", "first", {}, new Uint8Array())
  const second = tasks.submit("second", "second", {}, new Uint8Array())
  const rejected = assert.rejects(second, /hủy/)
  assert.equal(tasks.cancel("second"), true)
  assert.equal(closes, 0)
  releaseActive("done-first")
  assert.equal(await first, "done-first")
  await rejected
  assert.equal(await tasks.submit("third", "third", {}, new Uint8Array()), "third")
  assert.equal(creates, 1)
  assert.equal(closes, 0)
})

test("a worker that refuses later calls is replaced for the next job without retrying the failed one", async () => {
  let creates = 0
  let closes = 0
  const calls = []
  const tasks = new queue.TaskQueue(() => {
    creates++
    const mine = creates
    return {
      get reusable() { return mine > 1 },
      call(operation) {
        calls.push(operation)
        return mine === 1 ? Promise.reject(new Error("Texture worker exited.")) : Promise.resolve(operation)
      },
      close() { closes++ },
    }
  }, () => {})
  await assert.rejects(tasks.submit("first", "first", {}, new Uint8Array()), /exited/)
  assert.equal(await tasks.submit("second", "second", {}, new Uint8Array()), "second")
  assert.equal(creates, 2)
  assert.equal(closes, 1)
  assert.deepEqual(calls, ["first", "second"])
})

test("an operation-level failure keeps the worker for the next job", async () => {
  let creates = 0
  const tasks = new queue.TaskQueue(() => {
    creates++
    return {
      call: (operation) => operation === "bad" ? Promise.reject(new Error("native said no")) : Promise.resolve(operation),
      close() {},
    }
  }, () => {})
  await assert.rejects(tasks.submit("a", "bad", {}, new Uint8Array()), /native said no/)
  assert.equal(await tasks.submit("b", "good", {}, new Uint8Array()), "good")
  assert.equal(creates, 1)
})
