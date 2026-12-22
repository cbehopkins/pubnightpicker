export async function loginJourneyAdmin(page, baseURL, email, password) {
    await page.goto(baseURL, { waitUntil: "domcontentloaded" });
    await page.getByRole("link", { name: "Login", exact: true }).click();
    await page.getByLabel("Email Address").fill(email);
    await page.getByLabel("Password").fill(password);
    await page.getByRole("button", { name: "Login", exact: true }).click();
    await page.waitForURL(`${baseURL}/`);
    await page.getByRole("link", { name: "My Preferences", exact: true }).waitFor();
    await page.getByRole("link", { name: "Admin", exact: true }).waitFor();
}
