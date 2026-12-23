import { strict as assert } from "node:assert";
import { randomUUID } from "node:crypto";
import { Given, When, Then } from "@cucumber/cucumber";
import { doc, setDoc, updateDoc } from "firebase/firestore";
import { nextAvailablePollDate, withEmulatorAdmin, withEmulatorUser } from "../support/emulator.js";
import { londonDate, shiftDate } from "../support/calendar.js";
import { openAddVenueDialog, venuePicker } from "../support/poll-editor.js";

const BASE_URL = process.env.E2E_BASE_URL ?? "http://127.0.0.1:3000";
const TEXT_FIELDS = ["Name", "Address", "Venue Web Site", "Map", "Notes", "Link to Venue Image"];

When("{word} attempts to create a venue directly through Last Orders", async function (name) {
    const email = this.actorEmails?.get(name);
    assert.ok(email, `No registered email is available for ${name}`);
    this.venueWriteResponse = await withEmulatorUser(email, "journey-only-user-password-2026", async (auth) => {
        const response = await fetch(new URL("api/venues", process.env.VITE_LAST_ORDERS_API_BASE_URL), {
            method: "POST",
            headers: {
                Authorization: `Bearer ${await auth.currentUser.getIdToken()}`,
                "Content-Type": "application/json",
            },
            body: JSON.stringify({
                name: `Unauthorized Venue ${randomUUID()}`,
                venue_type: "pub",
                address: "Permission Boundary Road",
            }),
        });
        return { status: response.status, body: await response.text() };
    });
});

Then("Last Orders rejects {word}'s venue creation with forbidden", function (name) {
    assert.equal(this.venueWriteResponse.status, 403, `${name}'s Venue API write response: ${this.venueWriteResponse.body}`);
});

Given("a venue is available to open, current and past meets", async function () {
    const fixtureId = randomUUID();
    this.publicVenueId = `public-access-${fixtureId}`;
    this.publicVenueName = `Public Access Venue ${fixtureId}`;
    const today = londonDate();

    await withEmulatorAdmin(async (db, auth) => {
        const groupResponse = await fetch(new URL("api/groups?name=ampubnight", process.env.VITE_LAST_ORDERS_API_BASE_URL));
        const groupBody = await groupResponse.text();
        assert.equal(groupResponse.status, 200, groupBody);
        const groups = JSON.parse(groupBody).groups;
        assert.equal(groups.length, 1, "expected exactly one public default Group");
        const groupId = groups[0].id;

        const venueResponse = await fetch(new URL("api/venues", process.env.VITE_LAST_ORDERS_API_BASE_URL), {
            method: "POST",
            headers: {
                Authorization: `Bearer ${await auth.currentUser.getIdToken()}`,
                "Content-Type": "application/json",
            },
            body: JSON.stringify({
                name: this.publicVenueName,
                venue_type: "pub",
                address: "Public Access Road",
            }),
        });
        const venueBody = await venueResponse.text();
        assert.equal(venueResponse.status, 201, venueBody);
        this.publicVenueId = JSON.parse(venueBody).id;

        await Promise.all([
            setDoc(doc(db, "polls", `public-open-${fixtureId}`), {
                date: today,
                completed: false,
                groupId,
                selected: "",
                pubs: { [this.publicVenueId]: true },
            }),
            setDoc(doc(db, "polls", `public-current-${fixtureId}`), {
                date: today,
                completed: true,
                groupId,
                selected: this.publicVenueId,
            }),
            setDoc(doc(db, "polls", `public-past-${fixtureId}`), {
                date: shiftDate(today, -1),
                completed: true,
                groupId,
                selected: this.publicVenueId,
            }),
        ]);
    });
});

When("{word} views the public venue in Open Meets", async function (name) {
    const page = this.actors.get(name) ?? await this.openActor(name);
    await page.goto(`${BASE_URL}/active_polls`);
    await page.getByRole("heading", { name: "Active Polls", exact: true }).waitFor();
});

Then("{word} sees the public venue in Open Meets", async function (name) {
    const page = this.actors.get(name);
    await page.getByText(this.publicVenueName).waitFor();
});

When("{word} views the public venue in Current Meets", async function (name) {
    const page = this.actors.get(name) ?? await this.openActor(name);
    await page.goto(`${BASE_URL}/current_meets`);
    await page.getByRole("heading", { name: "Current Meets", exact: true }).waitFor();
});

Then("{word} sees the public venue details in Current Meets", async function (name) {
    const page = this.actors.get(name);
    await page.getByText(this.publicVenueName).waitFor();
    await page.getByText("Public Access Road", { exact: true }).first().waitFor();
});

When("{word} views the public venue in Past Meets", async function (name) {
    const page = this.actors.get(name);
    if (name === "anonymous") {
        await page.goto(`${BASE_URL}/past_meets`);
    } else {
        await page.getByRole("link", { name: "Past Meets", exact: true }).click();
        await page.waitForURL(`${BASE_URL}/past_meets`);
    }
    await page.getByRole("heading", { name: "Past Meets", exact: true }).waitFor();
});

Then("{word} sees the public venue in Past Meets", async function (name) {
    const page = this.actors.get(name);
    await page.getByText(this.publicVenueName).waitFor();
});

When("{word} views the venue catalogue without management permission", async function (name) {
    const page = this.actors.get(name);
    await page.goto(`${BASE_URL}/venues`);
});

Then("{word} sees the public venue without management actions", async function (name) {
    const page = this.actors.get(name);
    await page.getByText(this.publicVenueName).waitFor();
    await page.getByRole("link", { name: "New Venue", exact: true }).waitFor({ state: "hidden" });
    await page.getByRole("button", { name: "Delete", exact: true }).waitFor({ state: "hidden" });
    assert.equal(await page.getByRole("link", { name: this.publicVenueName, exact: true }).count(), 0);
});

export async function createJourneyLocation() {
    return withEmulatorAdmin(async (_db, auth) => {
        const response = await fetch(new URL("api/locations", process.env.VITE_LAST_ORDERS_API_BASE_URL), {
            method: "POST",
            headers: {
                Authorization: `Bearer ${await auth.currentUser.getIdToken()}`,
                "Content-Type": "application/json",
            },
            body: JSON.stringify({ name: `Journey Location ${randomUUID()}` }),
        });
        const body = await response.text();
        assert.equal(response.status, 201, body);
        return JSON.parse(body);
    });
}

export async function fillVenue(page, details) {
    await page.getByLabel("Venue Type", { exact: true }).selectOption({ label: details["Venue Type"] });
    if (details.Location) {
        await page.getByLabel("Location", { exact: true }).selectOption({ label: details.Location });
    }
    for (const field of TEXT_FIELDS) {
        await page.getByLabel(field, { exact: true }).fill(details[field] ?? "");
    }
    for (const field of ["Parking", "Dog Friendly", "Beer Garden", "Banned"]) {
        await page.getByRole("checkbox", { name: field, exact: true }).setChecked(details[field] === "true");
    }
    if (details["Venue Type"] !== "Restaurant") {
        await page.getByRole("checkbox", { name: "Food", exact: true }).setChecked(details.Food === "true");
    }
}

export async function saveVenue(page, expectedPatchStatus = null) {
    const url = page.url();
    const isEditing = new URL(url).pathname !== "/venues/new";
    const patchResponse = isEditing
        ? page.waitForResponse((response) => response.request().method() === "PATCH" && response.url().includes("/api/venues/"))
        : null;
    await page.getByRole("button", { name: "Save", exact: true }).click();
    if (!isEditing) {
        await page.waitForURL(`${BASE_URL}/venues`);
        await page.getByLabel("Filter by venue type:", { exact: true }).selectOption("all");
        return;
    }
    const response = await patchResponse;
    if (expectedPatchStatus === null) {
        assert.ok([200, 409].includes(response.status()), `Venue patch response status: ${response.status()}`);
    } else {
        assert.equal(response.status(), expectedPatchStatus, `Venue patch response status: ${response.status()}`);
    }
    if (response.status() === 200) {
        await page.waitForURL(`${BASE_URL}/venues`);
        await page.getByLabel("Filter by venue type:", { exact: true }).selectOption("all");
    } else {
        assert.equal(page.url(), url, "A conflicting venue update should keep the editor open");
    }
    return response.status();
}

async function waitForVenueFieldValue(page, field, value) {
    await page.waitForFunction(({ fieldName, fieldValue }) => {
        const label = [...document.querySelectorAll("label")].find((item) => item.textContent?.trim() === fieldName);
        const input = label && document.getElementById(label.htmlFor);
        return input?.value === fieldValue;
    }, { fieldName: field, fieldValue: value });
    return page.getByLabel(field, { exact: true }).inputValue();
}

When("{word} opens Manage Venues", async function (name) {
    const page = this.actors.get(name);
    this.journeyLocation ??= await createJourneyLocation();
    await page.getByRole("link", { name: "Manage Venues", exact: true }).click();
    await page.getByRole("link", { name: "New Venue", exact: true }).waitFor();
    await page.getByLabel("Filter by venue type:", { exact: true }).selectOption("all");
});

When("{word} creates a {string} venue with these details:", async function (name, type, table) {
    const page = this.actors.get(name);
    this.venueSuffix = randomUUID();
    this.venueDetails = { ...table.rowsHash(), "Venue Type": type };
    this.venueDetails.Name = `${this.venueDetails.Name} ${this.venueSuffix}`;
    this.journeyLocation ??= await createJourneyLocation();
    this.venueDetails.Location = this.journeyLocation.name;
    await page.getByRole("link", { name: "Manage Venues", exact: true }).click();
    await page.getByRole("link", { name: "New Venue", exact: true }).click();
    await fillVenue(page, this.venueDetails);
    await saveVenue(page);
    await page.getByRole("link", { name: this.venueDetails.Name, exact: true }).waitFor();
});

Then("{word} sees the journey venue listed as {string}", async function (name, type) {
    const page = this.actors.get(name);
    await page.getByLabel("Filter by venue type:", { exact: true }).selectOption({ label: type });
    await page.getByRole("link", { name: this.venueDetails.Name, exact: true }).waitFor();
});

When("{word} opens the journey venue for editing", async function (name) {
    const page = this.actors.get(name);
    await page.getByRole("link", { name: this.venueDetails.Name, exact: true }).click();
    await page.getByLabel("Name", { exact: true }).waitFor();
    const venuePath = new URL(page.url()).pathname;
    assert.match(venuePath, /^\/venues\/[^/]+$/);
    assert.notEqual(venuePath, "/venues/new");
    if (this.journeyVenuePath) {
        assert.equal(venuePath, this.journeyVenuePath, "Editing must preserve the venue identity");
    } else {
        this.journeyVenuePath = venuePath;
    }
});

Then("{word} sees the saved journey venue details", async function (name) {
    const page = this.actors.get(name);
    for (const field of TEXT_FIELDS) {
        assert.equal(await page.getByLabel(field, { exact: true }).inputValue(), this.venueDetails[field] ?? "", field);
    }
    const selectedType = await page.getByLabel("Venue Type", { exact: true }).locator("option:checked").innerText();
    assert.equal(selectedType, this.venueDetails["Venue Type"]);
    const selectedLocation = await page.getByLabel("Location", { exact: true }).locator("option:checked").innerText();
    assert.equal(selectedLocation, this.venueDetails.Location);
    for (const field of ["Parking", "Dog Friendly", "Beer Garden", "Banned"]) {
        assert.equal(await page.getByRole("checkbox", { name: field, exact: true }).isChecked(), this.venueDetails[field] === "true", field);
    }
    if (selectedType === "Restaurant") {
        assert.equal(await page.getByRole("checkbox", { name: "Food", exact: true }).count(), 0);
    } else {
        assert.equal(await page.getByRole("checkbox", { name: "Food", exact: true }).isChecked(), this.venueDetails.Food === "true");
    }
});

When("{word} updates the journey venue with these details:", async function (name, table) {
    const page = this.actors.get(name);
    this.originalVenueName = this.venueDetails.Name;
    this.venueDetails = { ...this.venueDetails, ...table.rowsHash() };
    this.venueDetails.Name = `${this.venueDetails.Name} ${this.venueSuffix}`;
    await fillVenue(page, this.venueDetails);
    await saveVenue(page);
    await page.getByRole("link", { name: this.venueDetails.Name, exact: true }).waitFor();
});

When("{word} changes the journey venue field {string} to {string}", async function (_name, field, value) {
    const page = this.actors.get(_name);
    if (new URL(page.url()).pathname === "/venues") {
        await page.getByRole("link", { name: this.venueDetails.Name, exact: true }).click();
        await page.getByLabel("Name", { exact: true }).waitFor();
    }
    await page.getByLabel(field, { exact: true }).fill(value);
    const status = await saveVenue(page);
    if (status === 409) {
        await waitForVenueFieldValue(page, field, value);
    }
    if (field === "Name" && status === 200) {
        this.venueDetails.Name = value;
        await page.getByRole("link", { name: value, exact: true }).waitFor();
    }
});

When("{word} retries the journey venue field {string} to {string}", async function (name, field, value) {
    const page = this.actors.get(name);
    await page.getByLabel(field, { exact: true }).fill(value);
    await saveVenue(page, 200);
    if (field === "Name") {
        this.venueDetails.Name = value;
        await page.getByRole("link", { name: value, exact: true }).waitFor();
    }
});

When("{word} saves the journey venue", async function (name) {
    await saveVenue(this.actors.get(name));
});

When("{word} drafts the journey venue field {string} to {string}", async function (name, field, value) {
    const page = this.actors.get(name);
    if (new URL(page.url()).pathname === "/venues") {
        await page.getByRole("link", { name: this.venueDetails.Name, exact: true }).click();
        await page.getByLabel("Name", { exact: true }).waitFor();
    }
    await page.getByLabel(field, { exact: true }).fill(value);
});

Then("{word} sees the journey venue field {string} as {string}", async function (name, field, value) {
    const page = this.actors.get(name);
    assert.equal(await waitForVenueFieldValue(page, field, value), value, field);
});

Then("{word} sees a field conflict for {string}", async function (name, field) {
    const page = this.actors.get(name);
    await page.getByRole("alert").getByText(`Conflicting fields: ${field}`, { exact: true }).waitFor();
    await page.getByRole("button", { name: "Load current venue", exact: true }).waitFor();
});

When("{word} loads the current venue after a field conflict", async function (name) {
    const page = this.actors.get(name);
    await page.getByRole("button", { name: "Load current venue", exact: true }).click();
});

Then("{word} sees the renamed journey venue without reloading", async function (name) {
    const page = this.actors.get(name);
    assert.equal(page.url(), `${BASE_URL}/venues`);
    await page.getByRole("link", { name: this.venueDetails.Name, exact: true }).waitFor();
    await page.getByRole("link", { name: this.originalVenueName, exact: true }).waitFor({ state: "hidden" });
});

When("{word} changes the journey venue type to {string}", async function (name, type) {
    const page = this.actors.get(name);
    await page.getByLabel("Venue Type", { exact: true }).selectOption({ label: type });
    this.venueDetails["Venue Type"] = type;
    if (type === "Restaurant") {
        this.venueDetails.Food = "true";
    }
    await saveVenue(page);
    await page.getByRole("link", { name: this.venueDetails.Name, exact: true }).waitFor();
});

Then("{word} no longer sees the journey venue under {string}", async function (name, type) {
    const page = this.actors.get(name);
    assert.equal(page.url(), `${BASE_URL}/venues`);
    await page.getByLabel("Filter by venue type:", { exact: true }).selectOption({ label: type });
    await page.getByRole("link", { name: this.venueDetails.Name, exact: true }).waitFor({ state: "hidden" });
});

Then("{word} can select the edited journey venue in the poll picker", async function (name) {
    const page = this.actors.get(name);
    const pollDate = await withEmulatorAdmin(nextAvailablePollDate);
    await page.getByRole("link", { name: "Active Polls", exact: true }).click();
    await page.getByRole("heading", { name: "Add Poll", exact: true }).waitFor();
    await page.locator('input[type="date"]').fill(pollDate);
    const addPollButton = page.getByRole("button", { name: "Add Poll", exact: true });
    await page.waitForFunction((date) => {
        const input = document.querySelector('input[type="date"]');
        const button = [...document.querySelectorAll("button")].find((item) => item.textContent?.trim() === "Add Poll");
        return input?.value === date && button && !button.disabled;
    }, pollDate);
    await addPollButton.click();
    const heading = page.getByRole("heading", { name: pollDate, exact: true });
    await heading.waitFor();
    const poll = heading.locator("../..");
    const dialog = await openAddVenueDialog(page, poll);
    await dialog.getByLabel("Filter by venue type:", { exact: true }).selectOption({ label: this.venueDetails["Venue Type"] });
    const picker = venuePicker(dialog);
    await picker.selectOption({ label: this.venueDetails.Name });
    assert.equal(await picker.getByRole("option", { name: this.originalVenueName, exact: true }).count(), 0);
    assert.equal(await picker.locator("option:checked").innerText(), this.venueDetails.Name);
    await dialog.getByRole("button", { name: "Add venue", exact: true }).click();
    await page.getByRole("alert").getByText(/marked as banned/i).waitFor();
    await poll.getByRole("button", { name: "Delete Poll", exact: true }).click();
    await heading.waitFor({ state: "hidden" });
});

When("{word} deletes the journey venue", async function (name) {
    const page = this.actors.get(name);
    await page.getByRole("link", { name: "Manage Venues", exact: true }).click();
    await page.getByLabel("Filter by venue type:", { exact: true }).selectOption("all");
    const venueLink = page.getByRole("link", { name: this.venueDetails.Name, exact: true });
    await venueLink.waitFor();
    await venueLink.locator("..").getByRole("button", { name: "Delete", exact: true }).click();
    await venueLink.waitFor({ state: "hidden" });
});

When("{word}'s delete races with a venue update", async function (name) {
    const page = this.actors.get(name);
    const venueLink = page.getByRole("link", { name: this.venueDetails.Name, exact: true });
    const venuePath = new URL(await venueLink.getAttribute("href"), BASE_URL).pathname;
    const venueId = venuePath.split("/").at(-1);
    let updateApplied = false;
    this.staleDeleteAttempts = 0;
    this.deleteRaceMatcher = (url) => url.pathname.endsWith(`/api/venues/${venueId}`);
    this.deleteRaceHandler = async (route) => {
        if (route.request().method() === "DELETE") {
            this.staleDeleteAttempts += 1;
            if (!updateApplied) {
                await withEmulatorAdmin(async (db) => {
                    await updateDoc(doc(db, "pubs", venueId), {
                        notes: "Changed while delete was in flight",
                    });
                });
                updateApplied = true;
            }
        }
        await route.continue();
    };
    await page.route(this.deleteRaceMatcher, this.deleteRaceHandler);
    const deleteResponse = page.waitForResponse((response) =>
        response.request().method() === "DELETE" && response.url().includes(`/api/venues/${venueId}`));
    await venueLink.locator("..").getByRole("button", { name: "Delete", exact: true }).click();
    const response = await deleteResponse;
    assert.equal(response.status(), 412, "the in-flight delete should be rejected as stale");
});

Then("{word} reviews the current venue after stale deletion", async function (name) {
    const page = this.actors.get(name);
    const alert = page.getByRole("alert");
    await alert.getByText("Changed while delete was in flight", { exact: false }).waitFor();
    await alert.getByText(this.venueDetails.Name, { exact: true }).waitFor();
    await page.getByRole("button", { name: "Delete reviewed venue", exact: true }).waitFor();
    assert.equal(this.staleDeleteAttempts, 1, "stale deletion must not be retried automatically");
});

When("{word} deliberately retries the reviewed deletion", async function (name) {
    const page = this.actors.get(name);
    const deleteResponse = page.waitForResponse((response) =>
        response.request().method() === "DELETE" && response.url().includes("/api/venues/"));
    await page.getByRole("button", { name: "Delete reviewed venue", exact: true }).click();
    const response = await deleteResponse;
    assert.equal(response.status(), 204, "a deliberate retry with the reviewed token should delete the venue");
    await page.unroute(this.deleteRaceMatcher, this.deleteRaceHandler);
});

Then("{word} no longer sees the journey venue without reloading", async function (name) {
    const page = this.actors.get(name);
    assert.equal(page.url(), `${BASE_URL}/venues`);
    await page.getByRole("link", { name: this.venueDetails.Name, exact: true }).waitFor({ state: "hidden" });
});
