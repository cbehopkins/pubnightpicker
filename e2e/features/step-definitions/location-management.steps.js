import { randomUUID } from "node:crypto";
import { When, Then } from "@cucumber/cucumber";

const BASE_URL = process.env.E2E_BASE_URL || "http://127.0.0.1:3000";

When("the admin opens Location management", async function () {
    const admin = this.actors.get("admin");
    await admin.goto(new URL("/venues", BASE_URL).toString(), { waitUntil: "domcontentloaded" });
    await admin.getByRole("tab", { name: "Edit locations", exact: true }).click();
    await admin.getByText("Create Location", { exact: true }).waitFor();
});

When("the admin creates Location {string}", async function (name) {
    const admin = this.actors.get("admin");
    const uniqueName = `${name} ${randomUUID().slice(0, 8)}`;
    this.locationName = uniqueName;
    this.createdLocationName = uniqueName;
    await admin.getByLabel("Name", { exact: true }).fill(uniqueName);
    await admin.getByRole("button", { name: "Create", exact: true }).click();
});

Then("the admin sees Location {string}", async function (_name) {
    const admin = this.actors.get("admin");
    await admin.getByText(this.locationName, { exact: true }).waitFor();
});

When("the admin edits Location {string} to {string}", async function (_oldName, newName) {
    const admin = this.actors.get("admin");
    const row = admin.getByRole("row").filter({ hasText: this.locationName });
    await row.getByRole("button", { name: "Edit", exact: true }).click();
    const updatedName = `${newName} ${randomUUID().slice(0, 8)}`;
    this.locationName = updatedName;
    await admin.getByLabel("Name", { exact: true }).fill(updatedName);
    await admin.getByRole("button", { name: "Save", exact: true }).click();
});

Then("the admin does not see Location {string}", async function (_name) {
    const admin = this.actors.get("admin");
    await admin.getByText(this.locationName, { exact: true }).waitFor({ state: "detached" });
});

When("the admin tombstones Location {string}", async function (_name) {
    const admin = this.actors.get("admin");
    admin.once("dialog", (dialog) => dialog.accept());
    const row = admin.getByRole("row").filter({ hasText: this.locationName });
    await row.getByRole("button", { name: "Tombstone", exact: true }).click();
});

Then("the admin sees the Location changes in the audit", async function () {
    const admin = this.actors.get("admin");
    await admin.getByRole("link", { name: "Admin", exact: true }).click();
    await admin.getByRole("button", { name: "Logs", exact: true }).click();
    const section = admin.locator("section").filter({ has: admin.getByRole("heading", { name: "Venue and Location Audit" }) });
    for (const [action, name] of [["create", this.createdLocationName], ["update", this.locationName], ["delete", this.locationName]]) {
        const row = section.getByRole("row").filter({ has: admin.getByText(name, { exact: true }) });
        await row.filter({ has: admin.getByRole("cell", { name: action, exact: true }) }).waitFor();
    }
});
