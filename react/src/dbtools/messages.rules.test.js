import { readFile } from "node:fs/promises";

import {
    assertFails,
    assertSucceeds,
    initializeTestEnvironment,
} from "@firebase/rules-unit-testing";
import { afterAll, beforeAll, beforeEach, describe, expect, it, vi } from "vitest";
import { addDoc, collection, deleteDoc, doc, getDoc, getDocs, query, setDoc, updateDoc, where } from "firebase/firestore";

vi.mock("../firebase", () => ({ db: {} }));

const PROJECT_ID = "demo-pubnightpicker-messages-rules";
const baseTimestamp = new Date("2026-05-07T12:00:00.000Z");

let testEnv;

function globalMessage(overrides = {}) {
    return {
        text: "Hello world",
        name: "Test User",
        uid: "user-a",
        createdAt: baseTimestamp,
        scopeType: "global",
        scopeId: "main",
        ...overrides,
    };
}

function eventMessage(pollId = "poll-1", overrides = {}) {
    return {
        text: "Event chat message",
        name: "Test User",
        uid: "user-a",
        createdAt: baseTimestamp,
        scopeType: "event",
        scopeId: pollId,
        ...overrides,
    };
}

beforeAll(async () => {
    const rules = await readFile(new URL("../../firestore.rules", import.meta.url), "utf8");
    testEnv = await initializeTestEnvironment({
        projectId: PROJECT_ID,
        firestore: {
            host: "127.0.0.1",
            port: parseInt(process.env.VITEST_FIRESTORE_PORT ?? "9080"),
            rules,
        },
    });
});

afterAll(async () => {
    if (testEnv) await testEnv.cleanup();
});

beforeEach(async () => {
    await testEnv.clearFirestore();
    await testEnv.withSecurityRulesDisabled(async (context) => {
        const adminDb = context.firestore();

        // Set up roles
        await setDoc(doc(adminDb, "roles", "canChat"), { "user-a": true, "user-b": true });
        await setDoc(doc(adminDb, "roles", "canDeleteAnyMessage"), { "moderator": true });
        await setDoc(doc(adminDb, "roles", "admin"), { "adminUser": true });

        // Seed an existing message from user-a for delete tests
        await setDoc(doc(adminDb, "messages", "existing-msg"), globalMessage({ uid: "user-a" }));

        // Seed an existing message from user-b for cross-user delete tests
        await setDoc(doc(adminDb, "messages", "other-msg"), globalMessage({ uid: "user-b" }));

        // A user without chat access must still be able to clean up their own messages.
        await setDoc(doc(adminDb, "messages", "self-only-msg"), globalMessage({ uid: "user-no-role" }));
    });
});

describe("messages firestore rules — migrated browser access", () => {
    it("denies canChat users reading messages", async () => {
        const db = testEnv.authenticatedContext("user-a").firestore();
        await assertFails(getDoc(doc(db, "messages", "existing-msg")));
    });

    it("denies unauthenticated reads", async () => {
        const db = testEnv.unauthenticatedContext().firestore();
        await assertFails(getDoc(doc(db, "messages", "existing-msg")));
    });

    it("denies reads for users without canChat role", async () => {
        const db = testEnv.authenticatedContext("user-no-role").firestore();
        await assertFails(getDoc(doc(db, "messages", "existing-msg")));
    });

    it("denies users without canChat reading or querying messages", async () => {
        const db = testEnv.authenticatedContext("user-no-role").firestore();
        await assertFails(getDoc(doc(db, "messages", "self-only-msg")));
        await assertFails(
            getDocs(query(collection(db, "messages"), where("uid", "==", "user-no-role")))
        );
    });
});

describe("messages firestore rules — creates", () => {
    it("denies canChat users creating global or event messages", async () => {
        const db = testEnv.authenticatedContext("user-a").firestore();
        await assertFails(addDoc(collection(db, "messages"), globalMessage()));
        await assertFails(addDoc(collection(db, "messages"), eventMessage("poll-1")));
    });

    it("denies create without scopeType", async () => {
        const db = testEnv.authenticatedContext("user-a").firestore();
        const noScopeType = globalMessage();
        delete noScopeType.scopeType;
        await assertFails(addDoc(collection(db, "messages"), noScopeType));
    });

    it("denies create without scopeId", async () => {
        const db = testEnv.authenticatedContext("user-a").firestore();
        const noScopeId = globalMessage();
        delete noScopeId.scopeId;
        await assertFails(addDoc(collection(db, "messages"), noScopeId));
    });

    it("denies create with invalid scopeType", async () => {
        const db = testEnv.authenticatedContext("user-a").firestore();
        await assertFails(
            addDoc(collection(db, "messages"), globalMessage({ scopeType: "unknown" }))
        );
    });

    it("denies create with empty scopeId", async () => {
        const db = testEnv.authenticatedContext("user-a").firestore();
        await assertFails(
            addDoc(collection(db, "messages"), globalMessage({ scopeId: "" }))
        );
    });

    it("denies create for users without canChat role", async () => {
        const db = testEnv.authenticatedContext("user-no-role").firestore();
        await assertFails(addDoc(collection(db, "messages"), globalMessage({ uid: "user-no-role" })));
    });

    it("denies create for unauthenticated users", async () => {
        const db = testEnv.unauthenticatedContext().firestore();
        await assertFails(addDoc(collection(db, "messages"), globalMessage()));
    });
});

describe("account and admin message access", () => {

    it("denies the cleanup query for non-admins without chat permission and anonymous users", async () => {
        for (const context of [testEnv.authenticatedContext("user-no-role"), testEnv.unauthenticatedContext()]) {
            await assertFails(getDocs(query(collection(context.firestore(), "messages"), where("uid", "==", "user-a"))));
        }
    });

    it("denies cross-user anonymization by a non-admin", async () => {
        const db = testEnv.authenticatedContext("user-b").firestore();
        await assertFails(updateDoc(doc(db, "messages", "existing-msg"), {
            uid: "__deleted_user__",
            name: "Deleted User",
            text: "{user deleted}",
            deletedUserUid: "user-a",
            deletedAt: baseTimestamp,
        }));
    });

    it("does not give an admin without chat or moderation roles general message write permissions", async () => {
        const db = testEnv.authenticatedContext("adminUser").firestore();
        const ref = doc(db, "messages", "existing-msg");
        await assertFails(updateDoc(ref, { text: "edited" }));
        await assertFails(addDoc(collection(db, "messages"), globalMessage({ uid: "adminUser" })));
        await assertFails(deleteDoc(ref));
    });

    it("denies incomplete or altered anonymization and scope changes", async () => {
        const ref = doc(testEnv.authenticatedContext("adminUser").firestore(), "messages", "existing-msg");
        for (const update of [
            { uid: "other-user" },
            { name: "Not anonymized" },
            { text: "Not anonymized" },
            { deletedUserUid: "user-b" },
            { deletedAt: baseTimestamp },
            { scopeId: "other-poll" },
        ]) {
            await assertFails(updateDoc(ref, update));
        }
    });
});

describe("messages firestore rules — deletes", () => {
    it("denies a user deleting their own message", async () => {
        const db = testEnv.authenticatedContext("user-a").firestore();
        await assertFails(deleteDoc(doc(db, "messages", "existing-msg")));
    });

    it("denies a user deleting another user's message", async () => {
        const db = testEnv.authenticatedContext("user-a").firestore();
        await assertFails(deleteDoc(doc(db, "messages", "other-msg")));
    });

    it("denies canDeleteAnyMessage deleting directly", async () => {
        const db = testEnv.authenticatedContext("moderator").firestore();
        await assertFails(deleteDoc(doc(db, "messages", "other-msg")));
    });

    it("denies unauthenticated deletes", async () => {
        const db = testEnv.unauthenticatedContext().firestore();
        await assertFails(deleteDoc(doc(db, "messages", "existing-msg")));
    });
});

describe("messages firestore rules — updates", () => {
    it("denies a user updating their own message", async () => {
        const db = testEnv.authenticatedContext("user-a").firestore();
        await assertFails(updateDoc(doc(db, "messages", "existing-msg"), { text: "edited" }));
    });

    it("denies a user updating another user's message", async () => {
        const db = testEnv.authenticatedContext("user-a").firestore();
        await assertFails(updateDoc(doc(db, "messages", "other-msg"), { text: "edited" }));
    });

    it("denies canDeleteAnyMessage updating directly", async () => {
        const db = testEnv.authenticatedContext("moderator").firestore();
        await assertFails(updateDoc(doc(db, "messages", "other-msg"), { text: "moderated" }));
    });
});

describe("chat_push_actions firestore rules", () => {
    it("denies reads by any authenticated user", async () => {
        const db = testEnv.authenticatedContext("user-a").firestore();
        await assertFails(getDoc(doc(db, "chat_push_actions", "msg-1")));
    });

    it("denies writes by any authenticated user", async () => {
        const db = testEnv.authenticatedContext("user-a").firestore();
        await assertFails(
            setDoc(doc(db, "chat_push_actions", "msg-1"), {
                scopeType: "global",
                scopeId: "main",
                notified: [],
                createdAt: baseTimestamp,
            })
        );
    });

    it("denies reads by unauthenticated users", async () => {
        const db = testEnv.unauthenticatedContext().firestore();
        await assertFails(getDoc(doc(db, "chat_push_actions", "msg-1")));
    });

    it("denies writes by unauthenticated users", async () => {
        const db = testEnv.unauthenticatedContext().firestore();
        await assertFails(
            setDoc(doc(db, "chat_push_actions", "msg-1"), {
                scopeType: "global",
                scopeId: "main",
                notified: [],
                createdAt: baseTimestamp,
            })
        );
    });
});
