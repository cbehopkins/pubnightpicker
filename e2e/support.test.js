import { strict as assert } from "node:assert";
import { test } from "node:test";
import { displayDate, londonDate, londonInstant, recurrenceDates, shiftDate } from "./features/support/calendar.js";
import { advanceApplicationTime } from "./features/support/application-clock.js";
import { waitForValue, waitForVenueNames, withEmulatorAdmin } from "./features/support/emulator.js";
import { createPushIdentity, installPushBoundary } from "./features/support/push-fixture.js";
import { parseCompleteBackendRecords } from "./features/support/backend-evidence.js";
import { createServer } from "node:http";
import { chromium } from "playwright";
import { setTimeout } from "node:timers/promises";
import { venuePicker, waitForStandingResponse } from "./features/support/poll-editor.js";
import { loginJourneyAdmin } from "./features/support/admin-session.js";

test("admin login waits for sign-in before a protected-page navigation", async () => {
    const browser = await chromium.launch({ headless: true });
    let releaseSignIn;
    const signInAllowed = new Promise((resolve) => { releaseSignIn = resolve; });
    let observeSignIn;
    const signInObserved = new Promise((resolve) => { observeSignIn = resolve; });
    let signedIn = false;
    const server = createServer(async (request, response) => {
        if (request.url === "/sign-in") {
            observeSignIn();
            await signInAllowed;
            signedIn = true;
            response.end("{}");
            return;
        }
        response.setHeader("Content-Type", "text/html");
        if (request.url === "/login") {
            response.end('<label>Email Address<input id="email"></label><label>Password<input type="password"></label><button onclick="fetch(\'/sign-in\').then(() => location.assign(\'/\'))">Login</button>');
        } else if (request.url === "/admin/users" && signedIn) {
            response.end("<h1>Manage Users</h1>");
        } else {
            response.end(signedIn
                ? '<a href="/preferences">My Preferences</a><a href="/admin/users">Admin</a>'
                : '<a href="/login">Login</a>');
        }
    });
    await new Promise((resolve) => server.listen(0, "127.0.0.1", resolve));
    try {
        const page = await browser.newPage();
        page.setDefaultTimeout(2_000);
        const baseURL = `http://127.0.0.1:${server.address().port}`;
        const login = loginJourneyAdmin(page, baseURL, "admin@test.local", "fixture-password");
        const outcome = login.then(() => "ready", (error) => error);
        await signInObserved;
        const beforeSignIn = await Promise.race([outcome, setTimeout(100, "pending")]);
        if (beforeSignIn instanceof Error) throw beforeSignIn;
        assert.equal(beforeSignIn, "pending", "the next step must not navigate while sign-in is pending");
        releaseSignIn();
        await login;
        await page.goto(`${baseURL}/admin/users`);
        await page.getByRole("heading", { name: "Manage Users", exact: true, level: 1 }).waitFor();
    } finally {
        releaseSignIn();
        await browser.close();
        await new Promise((resolve, reject) => server.close((error) => error ? reject(error) : resolve()));
    }
});

test("standing response waits for the streamed pressed state, not just a visible button", async () => {
    const browser = await chromium.launch({ headless: true });
    try {
        const page = await browser.newPage();
        page.setDefaultTimeout(2_000);
        await page.setContent('<table><tr><td>Journey Crown</td><td><button aria-pressed="false">Going</button></td></tr></table>');
        const observation = waitForStandingResponse(page.getByRole("row"));
        const outcome = observation.then(() => "ready", (error) => error);
        const beforeUpdate = await Promise.race([outcome, setTimeout(100, "pending")]);
        if (beforeUpdate instanceof Error) throw beforeUpdate;
        assert.equal(beforeUpdate, "pending", "the assertion must not succeed before attendance arrives");
        await page.getByRole("button", { name: "Going", exact: true }).evaluate((button) => {
            button.setAttribute("aria-pressed", "true");
        });
        await observation;
        await page.getByRole("button", { name: "Going", exact: true }).evaluate((button) => {
            button.setAttribute("aria-pressed", "false");
        });
        page.setDefaultTimeout(150);
        await assert.rejects(waitForStandingResponse(page.getByRole("row")), { name: "TimeoutError" });
    } finally {
        await browser.close();
    }
});

test("venue picker targets the Venue control after the Location and type filters", async () => {
    const browser = await chromium.launch({ headless: true });
    try {
        const page = await browser.newPage();
        await page.setContent('<div role="dialog"><label>Filter by location:<select><option>All</option></select></label><label>Filter by venue type:<select><option>Pub</option></select></label><label>Venue <select><option>Journey Pub</option></select></label></div>');
        const picker = venuePicker(page.getByRole("dialog"));
        assert.equal(await picker.locator("option").textContent(), "Journey Pub");
    } finally {
        await browser.close();
    }
});

test("venue fixture readiness waits for every exact name in the cached API list", async () => {
    let projected = false;
    let observeRead;
    const readObserved = new Promise((resolve) => { observeRead = resolve; });
    const requestedNames = [];
    const server = createServer((request, response) => {
        const url = new URL(request.url, "http://127.0.0.1");
        assert.equal(url.pathname, "/api/venues");
        assert.equal(url.searchParams.get("limit"), "100");
        const name = url.searchParams.get("name");
        requestedNames.push(name);
        response.setHeader("Content-Type", "application/json");
        response.end(JSON.stringify({
            venues: [{ name: `${name} from an older scenario` }, ...(projected ? [{ name }] : [])],
            next_cursor: null,
        }));
        observeRead();
    });
    await new Promise((resolve) => server.listen(0, "127.0.0.1", resolve));
    try {
        const readiness = waitForVenueNames(["Push First Pub fixture", "Push Restaurant fixture"],
            `http://127.0.0.1:${server.address().port}`);
        const outcome = readiness.then(() => "ready", (error) => error);
        await readObserved;
        const beforeProjection = await Promise.race([outcome, setTimeout(50, "pending")]);
        if (beforeProjection instanceof Error) throw beforeProjection;
        assert.equal(beforeProjection, "pending", "fixture setup must wait before opening a snapshot-only picker");
        projected = true;
        await readiness;
        assert.ok(requestedNames.filter((name) => name === "Push First Pub fixture").length >= 2);
        assert.ok(requestedNames.includes("Push Restaurant fixture"));
    } finally {
        await new Promise((resolve, reject) => server.close((error) => error ? reject(error) : resolve()));
    }
});

test("London dates distinguish summer midnight from UTC midnight", () => {
    assert.equal(londonDate(new Date("2026-06-30T23:30:00Z")), "2026-07-01");
    assert.equal(londonDate(new Date("2026-12-31T23:30:00Z")), "2026-12-31");
});

test("London local instants use the date's daylight-saving offset", () => {
    assert.equal(londonInstant("2026-07-04", "16:00"), "2026-07-04T16:00:00+01:00");
    assert.equal(londonInstant("2026-12-04", "16:00"), "2026-12-04T16:00:00+00:00");
});

test("recurrence targets cross month, leap-day and year boundaries", () => {
    const dates = recurrenceDates(new Date("2026-12-31T12:00:00Z"));
    assert.equal(dates.today, "2026-12-31");
    assert.equal(dates.monthly, "2027-01-10");
    assert.equal(dates.edited, "2027-01-12");
    assert.equal(dates.weekly, "2027-01-01");
    assert.equal(shiftDate("2028-02-28", 1), "2028-02-29");
    assert.equal(shiftDate("2028-02-29", 1), "2028-03-01");
    assert.equal(shiftDate("2026-10-24", 2), "2026-10-26");
});

test("Next Event display uses ordinal calendar dates", () => {
    assert.equal(displayDate("2027-01-01"), "1st January 2027");
    assert.equal(displayDate("2027-01-12"), "12th January 2027");
    assert.equal(displayDate("2027-01-23"), "23rd January 2027");
});

test("condition waits return the observed matching value", async () => {
    assert.equal(await waitForValue(async () => "ready", (value) => value === "ready", "synthetic value"), "ready");
});

test("privileged fixture access rejects non-journey projects and emulator addresses", async () => {
    const expected = {
        GOOGLE_CLOUD_PROJECT: "demo-pubnightpicker-journey",
        FIRESTORE_EMULATOR_HOST: "127.0.0.1:8080",
        FIREBASE_AUTH_EMULATOR_HOST: "127.0.0.1:9099",
    };
    const previous = Object.fromEntries(Object.keys(expected).map((name) => [name, process.env[name]]));
    let called = false;
    try {
        for (const name of Object.keys(expected)) {
            Object.assign(process.env, expected, { [name]: "invalid" });
            await assert.rejects(withEmulatorAdmin(() => { called = true; }), { name: "AssertionError" });
        }
        assert.equal(called, false);
    } finally {
        for (const [name, value] of Object.entries(previous)) {
            if (value === undefined) delete process.env[name];
            else process.env[name] = value;
        }
    }
});

test("a stalled read is bounded and retains its assertion context", async () => {
    await assert.rejects(waitForValue(() => new Promise(() => { }), () => false, "synthetic stalled read", 20), /synthetic stalled read/);
});

test("synthetic push identities are unique and have serialisable browser keys", () => {
    const first = createPushIdentity();
    const second = createPushIdentity();
    assert.notEqual(first.endpoint, second.endpoint);
    assert.equal(new URL(first.endpoint).hostname, "push.example.test");
    assert.equal(Buffer.from(first.keys.p256dh, "base64url").length, 65);
    assert.equal(Buffer.from(first.keys.p256dh, "base64url")[0], 4);
    assert.equal(Buffer.from(first.keys.auth, "base64url").length, 16);
    assert.equal(JSON.parse(JSON.stringify(first)).endpoint, first.endpoint);
});

test("the push fixture preserves browser CORS preflight enforcement", async () => {
    const methods = [];
    let allowPreflight = false;
    const frontend = createServer((_request, response) => {
        response.setHeader("Content-Type", "text/html");
        response.end("<!doctype html><title>CORS regression</title>");
    });
    const backend = createServer((request, response) => {
        methods.push(request.method);
        response.setHeader("Access-Control-Allow-Origin", `http://127.0.0.1:${frontend.address().port}`);
        response.setHeader("Access-Control-Allow-Methods", "PUT");
        response.setHeader("Access-Control-Allow-Headers", "Authorization, Content-Type");
        response.writeHead(request.method === "OPTIONS" && !allowPreflight ? 403 : 204);
        response.end();
    });
    const previousBaseURL = process.env.E2E_BASE_URL;
    let browser;
    try {
        await new Promise((resolve) => frontend.listen(0, "127.0.0.1", resolve));
        await new Promise((resolve) => backend.listen(0, "127.0.0.1", resolve));
        process.env.E2E_BASE_URL = `http://127.0.0.1:${frontend.address().port}`;
        browser = await chromium.launch({ headless: true });
        for (const permitted of [false, true]) {
            allowPreflight = permitted;
            methods.length = 0;
            const context = await browser.newContext();
            await installPushBoundary(context, "denied");
            const page = await context.newPage();
            await page.goto(process.env.E2E_BASE_URL);
            assert.equal(await page.evaluate(() => typeof window.__journeyPush), "object");
            const result = await page.evaluate(async (url) => {
                try {
                    const response = await fetch(url, {
                        method: "PUT",
                        headers: { Authorization: "Bearer synthetic-test-token", "Content-Type": "application/json" },
                        body: "{}",
                    });
                    return response.status;
                } catch {
                    return "blocked";
                }
            }, `http://127.0.0.1:${backend.address().port}/api/meet/example/candidates/example`);
            assert.equal(result, permitted ? 204 : "blocked", "the fixture must not bypass rejected preflights");
            assert.equal(methods.join(","), permitted ? "OPTIONS,PUT" : "OPTIONS");
            await context.close();
        }
    } finally {
        if (previousBaseURL === undefined) delete process.env.E2E_BASE_URL;
        else process.env.E2E_BASE_URL = previousBaseURL;
        await browser?.close();
        await Promise.all([frontend, backend].map((server) => new Promise((resolve, reject) => {
            server.close((error) => error ? reject(error) : resolve());
        })));
    }
});

test("backend JSONL parsing ignores only a partial final record", () => {
    const records = parseCompleteBackendRecords('{"msg":"ready"}\n{"msg":"partial"}');
    assert.equal(records.length, 1);
    assert.equal(records[0].msg, "ready");
    assert.throws(() => parseCompleteBackendRecords('{"msg":"ready"}\nnot-json\n'), /Malformed complete backend JSONL record at line 2/);
    assert.throws(() => parseCompleteBackendRecords('[]\n'), /is not an object/);
});

test("application clock helper sends advances only to its loopback endpoint", async () => {
    const server = createServer((request, response) => {
        assert.equal(request.method, "POST");
        assert.equal(request.url, "/clock");
        let body = "";
        request.setEncoding("utf8");
        request.on("data", (chunk) => { body += chunk; });
        request.on("end", () => {
            assert.deepEqual(JSON.parse(body), { instant: "2026-07-04T16:00:00+01:00" });
            response.setHeader("content-type", "application/json");
            response.end(JSON.stringify({ instant: "2026-07-04T16:00:00+01:00", scheduling_notified: true }));
        });
    });
    await new Promise((resolve) => server.listen(0, "127.0.0.1", resolve));
    try {
        const address = server.address();
        const result = await advanceApplicationTime("2026-07-04T16:00:00+01:00", `http://127.0.0.1:${address.port}`);
        assert.equal(result.scheduling_notified, true);
        await assert.rejects(advanceApplicationTime("2026-07-04T16:00:00Z", "https://clock.example.test"), /loopback/);
    } finally {
        await new Promise((resolve, reject) => server.close((error) => error ? reject(error) : resolve()));
    }
});

test("application clock helper reports control endpoint failures", async () => {
    const server = createServer((_request, response) => {
        response.statusCode = 409;
        response.setHeader("content-type", "application/json");
        response.end(JSON.stringify({ error: "application time cannot move backwards" }));
    });
    await new Promise((resolve) => server.listen(0, "127.0.0.1", resolve));
    try {
        const address = server.address();
        await assert.rejects(
            advanceApplicationTime("2026-07-04T16:00:00+01:00", `http://127.0.0.1:${address.port}`),
            /application time cannot move backwards/,
        );
    } finally {
        await new Promise((resolve, reject) => server.close((error) => error ? reject(error) : resolve()));
    }
});
