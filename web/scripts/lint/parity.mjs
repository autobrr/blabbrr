import assert from "node:assert/strict"
import { globSync } from "node:fs"
import { relative } from "node:path"

import { configDefaults } from "vitest/config"

export default class ParityReporter {
  onTestRunEnd(modules) {
    const expected = new Set(globSync(configDefaults.include, { exclude: configDefaults.exclude }))
    assert.ok(expected.size, "No web tests found. Run parity from the repository root.")
    for (const file of modules) {
      const path = relative(process.cwd(), file.moduleId)
      assert.ok(expected.delete(path), "Unexpected or repeated web test file: " + path)
      const tests = [...file.children.allTests()]
      assert.ok(tests.length, "No tests ran in " + path)
      for (const test of tests) {
        assert.equal(test.result().state, "passed", path + " did not pass: " + test.fullName)
      }
    }
    assert.deepEqual([...expected], [], "Run every web test file in parity. Check the Vitest include patterns and filters.")
  }
}
