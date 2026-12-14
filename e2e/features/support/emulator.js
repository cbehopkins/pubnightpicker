import { strict as assert } from "node:assert";
import { randomUUID } from "node:crypto";
import { setTimeout } from "node:timers/promises";
import { initializeTestEnvironment } from "@firebase/rules-unit-testing";
import { initializeApp, deleteApp } from "firebase/app";
import { getAuth, connectAuthEmulator, signInWithEmailAndPassword } from "firebase/auth";
import { collection, getDocsFromServer } from "firebase/firestore";
import { londonDate, shiftDate } from "./calendar.js";

export async function withEmulatorAdmin(operation) {
    assert.equal(process.env.GOOGLE_CLOUD_PROJECT, "demo-pubnightpicker-journey");
    assert.equal(process.env.FIRESTORE_EMULATOR_HOST, "127.0.0.1:8080");
    assert.equal(process.env.FIREBASE_AUTH_EMULATOR_HOST, "127.0.0.1:9099");
    const app = initializeApp({ apiKey: "journey-emulator-key", projectId: process.env.GOOGLE_CLOUD_PROJECT }, `journey-reader-${randomUUID()}`);
    const auth = getAuth(app);
    connectAuthEmulator(auth, "http://127.0.0.1:9099", { disableWarnings: true });
    try {
        await signInWithEmailAndPassword(auth, process.env.E2E_ADMIN_EMAIL, process.env.E2E_ADMIN_PASSWORD);
        const testEnv = await initializeTestEnvironment({
            projectId: process.env.GOOGLE_CLOUD_PROJECT,
            firestore: { host: "127.0.0.1", port: 8080 },
        });
        try {
            let result;
            await testEnv.withSecurityRulesDisabled(async (context) => {
                result = await operation(context.firestore(), auth);
            });
            return result;
        } finally {
            await testEnv.cleanup();
        }
    } finally {
        await deleteApp(app);
    }
}

export async function withEmulatorUser(email, password, operation) {
    assert.equal(process.env.GOOGLE_CLOUD_PROJECT, "demo-pubnightpicker-journey");
    assert.equal(process.env.FIREBASE_AUTH_EMULATOR_HOST, "127.0.0.1:9099");
    const app = initializeApp({ apiKey: "journey-emulator-key", projectId: process.env.GOOGLE_CLOUD_PROJECT }, `journey-user-${randomUUID()}`);
    const auth = getAuth(app);
    connectAuthEmulator(auth, "http://127.0.0.1:9099", { disableWarnings: true });
    try {
        await signInWithEmailAndPassword(auth, email, password);
        return await operation(auth);
    } finally {
        await deleteApp(app);
    }
}

export async function nextAvailablePollDate(db) {
    const snapshot = await getDocsFromServer(collection(db, "polls"));
    const usedDates = new Set(snapshot.docs.map((poll) => poll.data().date).filter((date) => typeof date === "string"));
    let date = shiftDate(londonDate(), 1);
    while (usedDates.has(date)) {
        date = shiftDate(date, 1);
    }
    return date;
}

export async function waitForVenueNames(names, baseURL = "http://127.0.0.1:8081") {
    for (const name of names) {
        const url = new URL("/api/venues", baseURL);
        url.searchParams.set("name", name);
        url.searchParams.set("limit", "100");
        await waitForValue(async () => {
            const response = await fetch(url);
            assert.equal(response.status, 200);
            return response.json();
        }, (page) => page.venues.some((venue) => venue.name === name), `Venue ${name} to be visible in the API`);
    }
}

export async function waitForValue(read, matches, description, timeout = 20_000) {
    const deadline = Date.now() + timeout;
    while (Date.now() < deadline) {
        const controller = new AbortController();
        let value;
        try {
            value = await Promise.race([
                read(),
                setTimeout(Math.max(1, deadline - Date.now()), undefined, { signal: controller.signal }).then(() => {
                    throw new Error(`Timed out waiting for ${description}`);
                }),
            ]);
        } finally {
            controller.abort();
        }
        if (matches(value)) return value;
        await setTimeout(100);
    }
    throw new Error(`Timed out waiting for ${description}`);
}
