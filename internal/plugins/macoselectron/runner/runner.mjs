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

let page;
try {
  const rawRequest = await fs.readFile(requestPath, "utf8");
  const request = JSON.parse(rawRequest);
  for (const field of ["executable_path", "screenshot_path", "window_title", "heading_text"]) {
    if (typeof request[field] !== "string" || request[field].length === 0) {
      throw new Error(`invalid runner request field: ${field}`);
    }
  }
  for (const field of ["launch_timeout_ms", "window_timeout_ms", "action_timeout_ms"]) {
    if (!Number.isSafeInteger(request[field]) || request[field] <= 0) {
      throw new Error(`invalid runner request field: ${field}`);
    }
  }

  screenshotPath = path.resolve(request.screenshot_path);
  let heading;
  await record("window_visible", async () => {
    app = await electron.launch({
      executablePath: request.executable_path,
      timeout: request.launch_timeout_ms,
    });
    page = await app.firstWindow({ timeout: request.window_timeout_ms });
    await page.waitForLoadState("domcontentloaded", {
      timeout: request.window_timeout_ms,
    });
    heading = page.locator("h1");
    await heading.waitFor({ state: "visible", timeout: request.window_timeout_ms });
    return "first window and heading are visible";
  });

  if (!page || !heading) {
    throw new Error("first window or heading was not available after launch");
  }

  await record("heading_clicked", async () => {
    await heading.click({ timeout: request.action_timeout_ms });
    if (!page.isClosed()) {
      await page.waitForTimeout(50);
    }
    return "heading received a real click";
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

  await page.screenshot({ path: screenshotPath, fullPage: true });
} catch (error) {
  fatalError = safeMessage(error);
  if (page && !page.isClosed()) {
    try {
      screenshotPath = path.resolve(screenshotPath || resultPath + ".png");
      await page.screenshot({ path: screenshotPath, fullPage: true });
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
