import assert from "node:assert/strict";

export async function checkPlayerSurvey(page, homeURL, system, authorization) {
  const planet = system.planets.find(p => p.home);
  const surveyURL = orbit => homeURL + "/planets/" + orbit + "/survey";
  const selected = page.waitForResponse(surveyURL(planet.orbit));
  await page.getByRole("button", { name: `Survey ${planet.name}, orbit ${planet.orbit}`, exact: true }).click();
  const response = await selected;
  assert.equal(response.status(), 200);
  assert.equal(response.headers()["cache-control"], "no-store");
  const survey = await response.json();
  assert.deepEqual([survey.star, survey.planet, survey.orbit], [system.name, planet.name, planet.orbit]);
  assert.equal(survey.sectors.length, planet.sectors);
  assert.ok(survey.sectors.length > 0);
  await page.getByRole("heading", { name: "Planetary holdings" }).waitFor();
  assert.equal(await page.locator("table tbody tr").count(), survey.sectors.length);
  assert.equal(await page.locator("dd").first().innerText(), await page.evaluate(n => n.toLocaleString(), survey.holdings.population));
  // The seeded home has at least two orbits. Only its placed planet is explored.
  const unseen = planet.orbit === 1 ? 2 : 1;
  assert.ok(!system.planets.some(p => p.orbit === unseen));
  const hidden = await page.request.get(surveyURL(unseen), { headers: { Authorization: authorization } });
  const absent = await page.request.get(surveyURL(10), { headers: { Authorization: authorization } });
  assert.equal(hidden.status(), 404);
  assert.equal(absent.status(), 404);
  assert.equal(await hidden.text(), await absent.text());
  assert.equal((await page.request.get(surveyURL(planet.orbit))).status(), 401);
  if (process.env.GB_SURVEY_SCREENSHOT) await page.screenshot({ path: process.env.GB_SURVEY_SCREENSHOT, fullPage: true });
  await page.getByRole("button", { name: "Back to home system" }).click();
  await page.getByRole("heading", { name: system.name, exact: true }).waitFor();
  return survey;
}

export async function checkSurveyRecovery(page, homeURL, survey, ctl) {
  const url = homeURL + "/planets/" + survey.orbit + "/survey";
  const refresh = page.getByRole("button", { name: "Refresh", exact: true });
  const retry = page.getByRole("button", { name: "Retry" });
  let release;
  const gate = new Promise(resolve => { release = resolve; });
  await page.route(url, async route => {
    await gate;
    await route.fulfill({ json: { ...survey, sectors: [] } });
  }, { times: 1 });
  await page.getByRole("button", { name: `Survey ${survey.planet}, orbit ${survey.orbit}`, exact: true }).click();
  try {
    await page.getByRole("status").filter({ hasText: "Reading planet survey" }).waitFor();
  } finally { release(); }
  await page.getByText("No controlled sectors on this planet.").waitFor();
  await page.route(url, route => route.fulfill({ json: { ...survey, sectors: [{ x: survey.width, y: 0, terrain: "land" }] } }), { times: 1 });
  await refresh.click();
  await page.getByRole("alert").filter({ hasText: "Survey unavailable" }).waitFor();
  assert.equal(await page.getByRole("heading", { name: "Planetary holdings" }).count(), 0);
  await retry.click();
  await page.getByRole("table", { name: "Controlled sectors" }).waitFor();

  ctl("quiesce");
  try {
    const denied = page.waitForResponse(url);
    await refresh.click();
    assert.equal((await denied).status(), 503);
    await page.getByRole("alert").waitFor();
    assert.equal(await page.locator(".survey-surface").count(), 0);
  } finally { ctl("resume"); }
  // Advance only the disposable fixture, through its private operator CLI.
  ctl("update");
  const afterTurn = page.waitForResponse(url);
  await retry.click();
  const current = await (await afterTurn).json();
  assert.deepEqual([current.star, current.planet], [survey.star, survey.planet]);
  await page.getByRole("heading", { name: "Planetary holdings" }).waitFor();
  assert.equal(await page.locator("table tbody tr").count(), current.sectors.length);
  assert.equal(await page.locator("dd").first().innerText(), await page.evaluate(n => n.toLocaleString(), current.holdings.population));
  await page.route(url, route => route.fulfill({ status: 404, body: "Not Found" }), { times: 1 });
  await refresh.click();
  await page.getByRole("alert").filter({ hasText: "no longer visible" }).waitFor();
  assert.equal(await page.locator(".survey-surface").count(), 0);
  await page.getByRole("button", { name: "Back to home system" }).click();
  await page.getByRole("heading", { name: survey.star, exact: true }).waitFor();
}
