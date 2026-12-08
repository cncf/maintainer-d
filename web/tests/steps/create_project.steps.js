const { Given, When, Then } = require("@cucumber/cucumber");
const { expect } = require("@playwright/test");

const signInAsStaff = async (world) => {
  const login = process.env.TEST_STAFF_LOGIN || "staff-tester";
  await world.page.goto(
    `${world.bffBaseUrl}/auth/test-login?login=${encodeURIComponent(login)}`,
    { waitUntil: "domcontentloaded" }
  );
  await world.page.goto(world.baseUrl, { waitUntil: "domcontentloaded" });
  world.currentRole = "staff";
};

const kubeElastiRow = (world) => world.page.getByTestId("issue-row-123");

Given("I am signed in as a staff member", async function () {
  await signInAsStaff(this);
});

When("I open the Create Project page", async function () {
  await this.page.goto(`${this.baseUrl}/create/project`, { waitUntil: "domcontentloaded" });
  await expect(
    this.page.getByText("A project can be added once its .project repo has a maintainers.yaml.")
  ).toBeVisible({ timeout: 15000 });
  await expect(this.page.getByRole("heading", { name: "Create New Project" })).toHaveCount(0);
  await expect(kubeElastiRow(this)).toBeVisible({ timeout: 15000 });
});

Then("I see the onboarding issues table with these headings", async function (dataTable) {
  for (const [heading] of dataTable.raw()) {
    await expect(
      this.page.getByRole("columnheader", { name: heading, exact: true })
    ).toBeVisible();
  }
});

Then("the issue rows show only the project name without the onboarding prefix", async function () {
  const cell = kubeElastiRow(this).locator("td").nth(1);
  await expect(cell).toHaveText("KubeElasti");
});

Then(
  "the KubeElasti onboarding issue shows its .project repo and maintainers.yaml links with check marks",
  async function () {
    const row = kubeElastiRow(this);
    const repo = row.locator("a[href='https://github.com/example-org/.project']");
    await expect(repo).toHaveText("example-org/.project");
    const file = row.locator("a[href='https://github.com/example-org/.project/blob/main/maintainers.yaml']");
    await expect(file).toHaveText("maintainers.yaml");
    await expect(row.getByRole("img", { name: "Found" })).toHaveCount(2);
    await expect(row.getByRole("img", { name: "Not found" })).toHaveCount(0);
  }
);

When("I filter the onboarding issues by {string}", async function (text) {
  await this.page.getByLabel("Filter onboarding issues").fill(text);
});

Then("no onboarding issues match the filter", async function () {
  await expect(
    this.page.getByText("No onboarding issues match the filter.")
  ).toBeVisible();
});

Then("the maturity for the KubeElasti onboarding issue defaults to Sandbox", async function () {
  await expect(kubeElastiRow(this).getByRole("combobox")).toHaveValue("Sandbox");
});

When("I choose Incubating as the maturity for the KubeElasti onboarding issue", async function () {
  await kubeElastiRow(this).getByRole("combobox").selectOption("Incubating");
});

When("I click Add Project for the KubeElasti onboarding issue", async function () {
  const responsePromise = this.page.waitForResponse(
    (response) =>
      response.url().includes("/api/projects") && response.request().method() === "POST",
    { timeout: 20000 }
  );
  const button = kubeElastiRow(this).getByRole("button", { name: "Add Project" });
  await expect(button).toBeEnabled();
  await button.click();
  const response = await responsePromise;
  if (!response.ok()) {
    throw new Error(`Add project failed: ${response.status()} ${await response.text()}`);
  }
  this.createdProject = await response.json();
  await this.page.waitForURL(/\/projects\/\d+$/, { timeout: 20000 });
});

Then("a new Incubating project record is created", async function () {
  expect(this.createdProject.maturity).toBe("Incubating");
  await expect(
    this.page.getByRole("heading", { name: this.createdProject.name })
  ).toBeVisible({ timeout: 15000 });
});

Then(
  "Add Project is disabled for the Tidewatch onboarding issue because its .project repo has no maintainers.yaml",
  async function () {
    const row = this.page.getByTestId("issue-row-125");
    await expect(row.getByRole("button", { name: "Add Project" })).toBeDisabled();
    await expect(row.getByTitle("The .project repo has no maintainers.yaml yet.")).toBeVisible();
  }
);

Then(
  "Add Project is disabled for the Quillstream onboarding issue, which links to its GitHub org with a cross",
  async function () {
    const row = this.page.getByTestId("issue-row-126");
    await expect(row.getByRole("button", { name: "Add Project" })).toBeDisabled();
    await expect(row.getByRole("link", { name: "quillstream-io" })).toHaveAttribute(
      "href",
      "https://github.com/quillstream-io"
    );
    await expect(row.getByRole("img", { name: "Not found" })).toHaveCount(2);
    await expect(
      row.getByTitle("No .project repo at github.com/quillstream-io/.project yet.", { exact: false })
    ).toBeVisible();
  }
);

Then("the footnote shows the GitHub search used to find the onboarding issues", async function () {
  const link = this.page.getByRole("link", {
    name: 'repo:cncf/sandbox is:issue state:open label:"project onboarding"',
  });
  await expect(link).toBeVisible();
  await expect(link).toHaveAttribute("href", /^https:\/\/github\.com\/search\?type=issues&q=/);
});
