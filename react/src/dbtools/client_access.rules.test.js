import { readFile } from "node:fs/promises";
import { assertFails, assertSucceeds, initializeTestEnvironment } from "@firebase/rules-unit-testing";
import { collection, collectionGroup, deleteDoc, doc, getDoc, getDocs, setDoc, updateDoc } from "firebase/firestore";
import { afterAll, beforeAll, describe, expect, it } from "vitest";

const PROJECT_ID = "demo-pubnightpicker-client-denial-rules";
const documentPaths = [
    "polls/meet-1", "votes/meet-1", "attendance/meet-1", "comp_actions/meet-1", "open_actions/meet-1",
    "notification_req/request-1", "notification_ack/request-1", "poll_action_audit/audit-1",
    "admin_delete_requests/request-1", "admin_delete_request_audit/audit-1", "admin_delete_request_metrics/global",
    "pubs/venue-1", "roles/admin", "users/member-1", "user-public/member-1", "messages/message-1",
    "chat_push_actions/message-1", "config/diagnostics", "config/deployment", "config/admin_delete",
    "users/member-1/push_endpoints/endpoint-1", "unknown/parent/nested/document-1",
];

let testEnv;

beforeAll(async () => {
    const rules = await readFile(new URL("../../firestore.rules", import.meta.url), "utf8");
    testEnv = await initializeTestEnvironment({
        projectId: PROJECT_ID,
        firestore: { host: "127.0.0.1", port: parseInt(process.env.VITEST_FIRESTORE_PORT ?? "9080"), rules },
    });
    await testEnv.clearFirestore();
    await testEnv.withSecurityRulesDisabled(async (context) => {
        const db = context.firestore();
        await Promise.all(documentPaths.map((path) => setDoc(doc(db, path), { value: "original", "admin-1": true })));
    });
});

afterAll(async () => {
    await testEnv?.cleanup();
});

describe.each([
    ["anonymous", () => testEnv.unauthenticatedContext().firestore()],
    ["member", () => testEnv.authenticatedContext("member-1").firestore()],
    ["administrator", () => testEnv.authenticatedContext("admin-1").firestore()],
])("%s clients", (_label, getDatabase) => {
    it.each(documentPaths)("cannot read or mutate %s", async (path) => {
        const db = getDatabase();
        const segments = path.split("/");
        const parent = collection(db, ...segments.slice(0, -1));
        const existing = doc(db, path);
        await assertFails(getDoc(existing));
        await assertFails(getDocs(parent));
        await assertFails(setDoc(doc(parent, "new"), { value: "new" }));
        await assertFails(setDoc(existing, { value: "replacement" }));
        await assertFails(updateDoc(existing, { value: "changed" }));
        await assertFails(deleteDoc(existing));
    });

    it("cannot read missing documents or query nested collections", async () => {
        const db = getDatabase();
        await assertFails(getDoc(doc(db, "users", "missing")));
        await assertFails(getDocs(collectionGroup(db, "push_endpoints")));
    });
});

it("keeps trusted emulator access independent of client rules", async () => {
    await testEnv.withSecurityRulesDisabled(async (context) => {
        const db = context.firestore();
        const ref = doc(db, "users/member-1/push_endpoints/trusted");
        await assertSucceeds(setDoc(ref, { value: "created" }));
        await assertSucceeds(updateDoc(ref, { value: "updated" }));
        expect((await assertSucceeds(getDoc(ref))).data()).toEqual({ value: "updated" });
        expect((await assertSucceeds(getDocs(collectionGroup(db, "push_endpoints")))).size).toBeGreaterThan(0);
        await assertSucceeds(deleteDoc(ref));
    });
});