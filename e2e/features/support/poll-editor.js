export async function waitForStandingResponse(row) {
    const going = row.getByRole("button", { name: "Going", exact: true, pressed: true });
    await going.waitFor();
}

export async function openAddVenueDialog(page, poll) {
    await poll.getByRole("tab", { name: "Edit venues", exact: true }).click();
    await poll.getByRole("button", { name: "Add venue", exact: true }).click();
    const dialog = page.getByRole("dialog", { name: "Add a venue", exact: true });
    await dialog.waitFor();
    return dialog;
}

export function venuePicker(dialog) {
    return dialog.getByRole("combobox", { name: /^Venue\b/ });
}
