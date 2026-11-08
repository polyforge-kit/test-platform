import fs from "node:fs/promises";
import path from "node:path";
import { performance } from "node:perf_hooks";
import { _electron as electron } from "playwright-core";

const [requestPath, resultPath] = process.argv.slice(2);
if (!requestPath || !resultPath) {
  console.error("usage: node runner.mjs <request-json> <result-json>");
  process.exit(2);
}

const assertions = [];
let screenshotPath = "";
let fatalError = "";
let app;
let hidden = false;
let captureScreenshot = false;

const record = async (name, action) => {
  const startedAt = performance.now();
  try {
    const message = await action();
    assertions.push({
      name,
      status: "passed",
      duration_ms: Math.max(0, Math.round(performance.now() - startedAt)),
      ...(message ? { message } : {}),
    });
  } catch (error) {
    assertions.push({
      name,
      status: "failed",
      duration_ms: Math.max(0, Math.round(performance.now() - startedAt)),
      message: safeMessage(error),
    });
  }
};

const safeMessage = (error) => {
  const value = error instanceof Error ? error.message : String(error);
  return value.replace(/\s+/g, " ").slice(0, 500);
};

const installHiddenMode = async () => {
  await app.evaluate(({ app: electronApp, BrowserWindow }) => {
    electronApp.dock?.hide();
    const hideWindow = (window) => {
      window.setFocusable(false);
      window.hide();
    };
    BrowserWindow.getAllWindows().forEach(hideWindow);
    electronApp.on("browser-window-created", (_event, window) => hideWindow(window));
  });
};

const hiddenWindowState = async () => {
  return app.evaluate(({ BrowserWindow }) => ({
    e2e_hidden: process.env.E2E_HIDDEN,
    windows: BrowserWindow.getAllWindows().map((window) => ({
      visible: window.isVisible(),
      focused: window.isFocused(),
      focusable: window.isFocusable(),
    })),
  }));
};

const captureHiddenScreenshot = async () => {
  const base64 = await app.evaluate(async ({ BrowserWindow }) => {
    const window = BrowserWindow.getAllWindows()[0];
    if (!window) {
      throw new Error("no BrowserWindow is available for screenshot capture");
    }
    const image = await window.webContents.capturePage();
    if (image.isEmpty()) {
      throw new Error("hidden screenshot capture returned an empty image");
    }
    return image.toPNG().toString("base64");
  });
  await fs.writeFile(screenshotPath, Buffer.from(base64, "base64"), {
    mode: 0o600,
  });
};

const takeScreenshot = async () => {
  if (!captureScreenshot) {
    return;
  }
  if (hidden) {
    if (!app) {
      return;
    }
    await captureHiddenScreenshot();
    return;
  }
  if (!page || page.isClosed()) {
    return;
  }
  await page.screenshot({ path: screenshotPath, fullPage: true });
};

let page;
try {
  const rawRequest = await fs.readFile(requestPath, "utf8");
  const request = JSON.parse(rawRequest);
  for (const field of ["executable_path", "window_title", "heading_text"]) {
    if (typeof request[field] !== "string" || request[field].length === 0) {
      throw new Error(`invalid runner request field: ${field}`);
    }
  }
  for (const field of ["launch_timeout_ms", "window_timeout_ms", "action_timeout_ms"]) {
    if (!Number.isSafeInteger(request[field]) || request[field] <= 0) {
      throw new Error(`invalid runner request field: ${field}`);
    }
  }
  if (typeof request.capture_screenshot !== "boolean") {
    throw new Error("invalid runner request field: capture_screenshot");
  }
  captureScreenshot = request.capture_screenshot;
  if (captureScreenshot) {
    if (typeof request.screenshot_path !== "string" || request.screenshot_path.length === 0) {
      throw new Error("invalid runner request field: screenshot_path");
    }
    screenshotPath = path.resolve(request.screenshot_path);
  }
  hidden = process.platform === "darwin";
  if (Object.hasOwn(request, "hidden")) {
    if (typeof request.hidden !== "boolean") {
      throw new Error("invalid runner request field: hidden");
    }
    hidden = request.hidden;
  }
  let heading;
  const launchOptions = {
    executablePath: request.executable_path,
    timeout: request.launch_timeout_ms,
  };
  if (hidden) {
    launchOptions.env = { ...process.env, E2E_HIDDEN: "1" };
  }

  await record(hidden ? "window_mounted" : "window_visible", async () => {
    app = await electron.launch(launchOptions);
    if (hidden) {
      await installHiddenMode();
    }
    page = await app.firstWindow({ timeout: request.window_timeout_ms });
    await page.waitForLoadState("domcontentloaded", {
      timeout: request.window_timeout_ms,
    });
    heading = page.locator("h1");
    if (hidden) {
      await heading.waitFor({ state: "attached", timeout: request.window_timeout_ms });
      const state = await hiddenWindowState();
      if (state.e2e_hidden !== "1") {
        throw new Error(`E2E_HIDDEN was not propagated: got ${JSON.stringify(state.e2e_hidden)}`);
      }
      if (state.windows.length === 0) {
        throw new Error("first window is not mounted");
      }
      for (const window of state.windows) {
        if (window.visible || window.focused || window.focusable) {
          throw new Error(`hidden window is not background-safe: ${JSON.stringify(window)}`);
        }
      }
      return `first window and heading are mounted; windows=${JSON.stringify(state.windows)}`;
    }
    await heading.waitFor({ state: "visible", timeout: request.window_timeout_ms });
    return "first window and heading are visible";
  });

  if (!page || !heading) {
    throw new Error("first window or heading was not available after launch");
  }

  await record("heading_clicked", async () => {
    if (hidden) {
      await heading.evaluate((node) => node.click());
    } else {
      await heading.click({ timeout: request.action_timeout_ms });
    }
    if (!page.isClosed()) {
      await page.waitForTimeout(50);
    }
    return hidden ? "heading received a DOM click" : "heading received a real click";
  });

  await record("title_and_text", async () => {
    const title = await page.title();
    const text = (await heading.textContent()) ?? "";
    if (title !== request.window_title) {
      throw new Error(`window title mismatch: got ${JSON.stringify(title)}`);
    }
    if (text.trim() !== request.heading_text) {
      throw new Error(`heading text mismatch: got ${JSON.stringify(text)}`);
    }
    return `title=${JSON.stringify(title)} heading=${JSON.stringify(text.trim())}`;
  });

  await takeScreenshot();
} catch (error) {
  fatalError = safeMessage(error);
  if (captureScreenshot && ((hidden && app) || (page && !page.isClosed()))) {
    try {
      await takeScreenshot();
    } catch (screenshotError) {
      fatalError += `; screenshot failed: ${safeMessage(screenshotError)}`;
    }
  }
} finally {
  if (app) {
    try {
      await app.close();
    } catch (error) {
      const closeError = `app close failed: ${safeMessage(error)}`;
      fatalError = fatalError ? `${fatalError}; ${closeError}` : closeError;
    }
  }

  const result = {
    assertions,
    screenshot_path: screenshotPath,
    ...(fatalError ? { fatal_error: fatalError } : {}),
  };
  const temporaryPath = `${resultPath}.tmp`;
  await fs.writeFile(temporaryPath, JSON.stringify(result, null, 2) + "\n", {
    mode: 0o600,
  });
  await fs.rename(temporaryPath, resultPath);
}

if (fatalError) {
  process.exitCode = 1;
}
