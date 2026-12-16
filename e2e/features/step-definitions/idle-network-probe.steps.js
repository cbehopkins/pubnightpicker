import { strict as assert } from "node:assert";
import { Given, When, Then } from "@cucumber/cucumber";
import { doc, setDoc } from "firebase/firestore";
import { londonDate, shiftDate } from "../support/calendar.js";
import { waitForVenueNames, withEmulatorAdmin } from "../support/emulator.js";

const BASE_URL = process.env.E2E_BASE_URL ?? "http://127.0.0.1:3000";

Given("an idle measurement Meet references one isolated Venue", async function () {
    this.idleVenueId = "idle-measurement-venue";
    this.idleMeetId = "idle-measurement-meet";
    await withEmulatorAdmin(async (db) => {
        await setDoc(doc(db, "pubs", this.idleVenueId), {
            name: "Idle Measurement Venue",
            address: "1 Measurement Street",
            venueType: "pub",
            visible_group_ids: ["public-group"],
            food: false,
        });
        await setDoc(doc(db, "polls", this.idleMeetId), {
            date: shiftDate(londonDate(), 1),
            completed: false,
            pubs: { [this.idleVenueId]: true },
            selected: "",
            previousPubs: [],
            restaurant: null,
            restaurantTime: null,
        });
    });
    await waitForVenueNames(["Idle Measurement Venue"]);
});

When("I measure Active Polls and Current Meets for {int} minutes", { timeout: 360_000 }, async function (minutes) {
    const page = this.actors.get("default");
    await page.goto(`${BASE_URL}/active_polls`);
    await page.getByRole("heading", { name: "Active Polls", exact: true }).waitFor();
    await page.goto(`${BASE_URL}/current_meets`);
    await page.getByRole("heading", { name: "Current Meets", exact: true }).waitFor();

    this.resetNetworkObservation("default");
    const before = this.getNetworkObservation("default");
    assert.deepEqual(before, { requestCount: 0, responseBodyBytes: 0 });

    await page.evaluate(() => {
        Object.defineProperty(document, "visibilityState", { configurable: true, value: "hidden" });
        document.dispatchEvent(new Event("visibilitychange"));
    });

    await new Promise((resolve) => setTimeout(resolve, Number(process.env.E2E_IDLE_MEASURE_SECONDS ?? minutes * 60) * 1000));

    await page.evaluate(() => {
        Object.defineProperty(document, "visibilityState", { configurable: true, value: "visible" });
        document.dispatchEvent(new Event("visibilitychange"));
    });
    await page.waitForTimeout(1000);

    this.idleMeasurement = {
        durationSeconds: Number(process.env.E2E_IDLE_MEASURE_SECONDS ?? minutes * 60),
        fixture: "isolated demo emulators; one poll, one referenced Venue",
        before,
        afterHiddenInterval: this.getNetworkObservation("default"),
        omitted: ["HTTP headers", "transport framing", "platform traffic", "outbound backend connections"],
    };
});

Then("the idle measurement report is recorded", async function () {
    assert.ok(this.idleMeasurement, "idle measurement report must exist");
    await this.attach(JSON.stringify(this.idleMeasurement, null, 2), "application/json");
});
