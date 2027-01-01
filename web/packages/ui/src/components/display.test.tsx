import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it } from "vitest";
import { axe } from "vitest-axe";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "./card";
import { CodeBlock } from "./code-block";
import { EmptyState } from "./empty-state";
import { FormField } from "./form-field";
import { Input } from "./input";
import { PageHeader } from "./page-header";
import { Skeleton } from "./skeleton";
import { StatusBadge, toneForStatus } from "./status-badge";
import { Textarea } from "./textarea";

describe("Card", () => {
  it("composes header, title, description and content", async () => {
    const { container } = render(
      <Card>
        <CardHeader>
          <CardTitle>Usage</CardTitle>
          <CardDescription>Last 7 days</CardDescription>
        </CardHeader>
        <CardContent>body</CardContent>
      </Card>,
    );
    expect(screen.getByRole("heading", { name: "Usage" })).toBeTruthy();
    expect(screen.getByText("Last 7 days")).toBeTruthy();
    expect(await axe(container)).toHaveNoViolations();
  });
});

describe("Skeleton", () => {
  it("is hidden from assistive tech and merges className", () => {
    const { container } = render(<Skeleton className="h-4 w-20" />);
    const el = container.firstElementChild!;
    expect(el.getAttribute("aria-hidden")).toBe("true");
    expect(el.className).toContain("h-4");
    expect(el.className).toContain("animate-pulse");
  });
});

describe("EmptyState", () => {
  it("shows title, description and an action", async () => {
    const { container } = render(
      <EmptyState
        title="No applications"
        description="Create one to get started."
        action={<button type="button">Create</button>}
      />,
    );
    expect(screen.getByText("No applications")).toBeTruthy();
    expect(screen.getByText("Create one to get started.")).toBeTruthy();
    expect(screen.getByRole("button", { name: "Create" })).toBeTruthy();
    expect(await axe(container)).toHaveNoViolations();
  });
  it("renders without optional parts", () => {
    render(<EmptyState title="Nothing" />);
    expect(screen.getByText("Nothing")).toBeTruthy();
  });
});

describe("PageHeader", () => {
  it("renders an h1 with description, breadcrumbs slot and actions", async () => {
    const { container } = render(
      <PageHeader
        title="Applications"
        description="Deployed workloads"
        breadcrumbs={<nav aria-label="Breadcrumb">crumbs</nav>}
        actions={<button type="button">New</button>}
      />,
    );
    expect(screen.getByRole("heading", { level: 1, name: "Applications" })).toBeTruthy();
    expect(screen.getByText("Deployed workloads")).toBeTruthy();
    expect(screen.getByRole("navigation", { name: "Breadcrumb" })).toBeTruthy();
    expect(screen.getByRole("button", { name: "New" })).toBeTruthy();
    expect(await axe(container)).toHaveNoViolations();
  });
});

describe("FormField", () => {
  it("associates the label, hint and error with the control", async () => {
    const { container } = render(
      <FormField label="Name" hint="Lowercase only" error="Required">
        {(props) => <Input {...props} />}
      </FormField>,
    );
    const input = screen.getByLabelText("Name");
    expect(input.getAttribute("aria-invalid")).toBe("true");
    const describedBy = input.getAttribute("aria-describedby")!;
    expect(describedBy.split(" ").map((id) => document.getElementById(id)?.textContent)).toEqual([
      "Lowercase only",
      "Required",
    ]);
    expect(screen.getByRole("alert").textContent).toBe("Required");
    expect(await axe(container)).toHaveNoViolations();
  });
  it("can shrink below its content width so a long control does not widen a grid form", () => {
    const { container } = render(<FormField label="Name">{(props) => <Input {...props} />}</FormField>);
    expect((container.firstElementChild as HTMLElement).className).toContain("min-w-0");
  });
  it("marks required fields visually and semantically", () => {
    render(
      <FormField label="Name" required>
        {(props) => <Input {...props} />}
      </FormField>,
    );
    expect(screen.getByLabelText(/Name/).hasAttribute("required")).toBe(true);
  });
  it("omits aria-invalid and aria-describedby when there is nothing to describe", () => {
    render(<FormField label="Name">{(props) => <Input {...props} />}</FormField>);
    const input = screen.getByLabelText("Name");
    expect(input.getAttribute("aria-invalid")).toBeNull();
    expect(input.getAttribute("aria-describedby")).toBeNull();
  });
});

describe("Textarea in a FormField", () => {
  it("takes the label and error wiring like any other control", async () => {
    const { container } = render(
      <FormField label="Body" error="Too long">
        {(props) => <Textarea {...props} defaultValue="{}" />}
      </FormField>,
    );
    const textarea = screen.getByLabelText("Body") as HTMLTextAreaElement;
    expect(textarea.value).toBe("{}");
    expect(textarea.getAttribute("aria-invalid")).toBe("true");
    expect(await axe(container)).toHaveNoViolations();
  });
});

describe("StatusBadge", () => {
  it.each([
    ["Ready", "success"],
    ["running", "success"],
    ["SUCCEEDED", "success"],
    ["Building", "info"],
    ["Deploying", "info"],
    ["Pending", "info"],
    ["Waiting", "info"],
    ["Degraded", "warning"],
    ["Deleting", "muted"],
    ["Failed", "destructive"],
    ["error", "destructive"],
    ["Suspended", "neutral"],
    ["something-else", "neutral"],
  ])("maps %s to %s", (status, tone) => {
    expect(toneForStatus(status)).toBe(tone);
  });

  it("shows the label text (not color alone) and passes axe", async () => {
    const { container } = render(<StatusBadge tone="success">Ready</StatusBadge>);
    expect(screen.getByText("Ready")).toBeTruthy();
    expect(await axe(container)).toHaveNoViolations();
  });
  it("derives the tone from a status string", () => {
    const { container } = render(<StatusBadge status="Failed" />);
    expect(screen.getByText("Failed")).toBeTruthy();
    expect(container.firstElementChild?.getAttribute("data-tone")).toBe("destructive");
  });
});

describe("CodeBlock", () => {
  it("copies the code and announces it", async () => {
    const user = userEvent.setup();
    render(<CodeBlock code="kubectl get pods" />);
    expect(screen.getByText("kubectl get pods")).toBeTruthy();
    await user.click(screen.getByRole("button", { name: "Copy" }));
    expect(await navigator.clipboard.readText()).toBe("kubectl get pods");
    expect(screen.getByRole("button", { name: "Copied" })).toBeTruthy();
  });
  it("uses custom labels for i18n", () => {
    render(<CodeBlock code="x" copyLabel="コピー" copiedLabel="コピーしました" />);
    expect(screen.getByRole("button", { name: "コピー" })).toBeTruthy();
  });
  it("does not throw when the clipboard is unavailable", async () => {
    const user = userEvent.setup();
    render(<CodeBlock code="x" />);
    Object.defineProperty(navigator, "clipboard", {
      configurable: true,
      value: { writeText: () => Promise.reject(new Error("denied")) },
    });
    await user.click(screen.getByRole("button", { name: "Copy" }));
    expect(screen.getByRole("button", { name: "Copy" })).toBeTruthy();
  });
});
