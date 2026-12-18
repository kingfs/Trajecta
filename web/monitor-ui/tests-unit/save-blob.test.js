import assert from "node:assert/strict";
import { describe, it } from "node:test";

import { saveBlob } from "../src/lib/api.ts";

describe("saveBlob", () => {
  it("keeps the anchor and object URL alive past the click before cleaning them up", () => {
    const previousDocument = Object.getOwnPropertyDescriptor(globalThis, "document");
    const previousWindow = Object.getOwnPropertyDescriptor(globalThis, "window");
    const previousCreateObjectURL = Object.getOwnPropertyDescriptor(URL, "createObjectURL");
    const previousRevokeObjectURL = Object.getOwnPropertyDescriptor(URL, "revokeObjectURL");
    const appended = [];
    const link = {
      href: "",
      download: "",
      rel: "",
      clicked: 0,
      removed: 0,
      click() {
        this.clicked += 1;
      },
      remove() {
        this.removed += 1;
      },
    };
    let createdURLBlob = null;
    const revoked = [];
    let timer = null;
    let timerDelay = 0;
    try {
      Object.defineProperty(globalThis, "document", {
        configurable: true,
        value: {
          createElement(tag) {
            assert.equal(tag, "a");
            return link;
          },
          body: {
            appendChild(node) {
              appended.push(node);
            },
          },
        },
      });
      Object.defineProperty(globalThis, "window", {
        configurable: true,
        value: {
          setTimeout(callback, delay) {
            timer = callback;
            timerDelay = delay;
            return 1;
          },
        },
      });
      Object.defineProperty(URL, "createObjectURL", {
        configurable: true,
        value(blob) {
          createdURLBlob = blob;
          return "blob:test";
        },
      });
      Object.defineProperty(URL, "revokeObjectURL", {
        configurable: true,
        value(url) {
          revoked.push(url);
        },
      });

      const blob = new Blob(["trace"]);
      saveBlob(blob, "trace-1.http");

      assert.equal(createdURLBlob, blob);
      assert.equal(link.href, "blob:test");
      assert.equal(link.download, "trace-1.http");
      assert.equal(link.rel, "noopener");
      assert.deepEqual(appended, [link]);
      assert.equal(link.clicked, 1);
      // The Chromium race this helper fixes: no cleanup in the click's own task.
      assert.equal(link.removed, 0);
      assert.deepEqual(revoked, []);
      assert.equal(typeof timer, "function");
      assert.ok(timerDelay > 0);

      timer();
      assert.equal(link.removed, 1);
      assert.deepEqual(revoked, ["blob:test"]);
    } finally {
      if (previousDocument) Object.defineProperty(globalThis, "document", previousDocument);
      else delete globalThis.document;
      if (previousWindow) Object.defineProperty(globalThis, "window", previousWindow);
      else delete globalThis.window;
      if (previousCreateObjectURL) Object.defineProperty(URL, "createObjectURL", previousCreateObjectURL);
      else delete URL.createObjectURL;
      if (previousRevokeObjectURL) Object.defineProperty(URL, "revokeObjectURL", previousRevokeObjectURL);
      else delete URL.revokeObjectURL;
    }
  });
});
