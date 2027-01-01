import { render, screen } from "@testing-library/react";
import { afterEach, describe, expect, it } from "vitest";
import { HostnameLink } from "./hostname-link";
import { setRuntimeConfig } from "./runtime-config";

const baseConfig = { hydraPublicUrl: "", hydraClientId: "", redirectUri: "", apiBaseUrl: "" };

describe("HostnameLink", () => {
  afterEach(() => setRuntimeConfig(baseConfig));

  it("links to the https URL of the hostname in a new tab", () => {
    render(<HostnameLink hostname="web.apps.example.com" />);

    const link = screen.getByRole("link", { name: "https://web.apps.example.com" });
    expect(link.getAttribute("href")).toBe("https://web.apps.example.com");
    expect(link.getAttribute("target")).toBe("_blank");
    expect(link.getAttribute("rel")).toBe("noopener noreferrer");
  });

  it("renders nothing while the hostname is not recorded yet or for a worker", () => {
    const { container } = render(<HostnameLink hostname="" />);

    expect(container.textContent).toBe("");
  });

  it("appends the configured public port, which the local dev cluster serves on", () => {
    setRuntimeConfig({ ...baseConfig, appsPublicPort: "9443" });
    render(<HostnameLink hostname="web.apps.localtest.me" />);

    const link = screen.getByRole("link", { name: "https://web.apps.localtest.me:9443" });
    expect(link.getAttribute("href")).toBe("https://web.apps.localtest.me:9443");
  });

  it("ignores a port that is not a valid number", () => {
    setRuntimeConfig({ ...baseConfig, appsPublicPort: "abc" });
    render(<HostnameLink hostname="web.apps.example.com" />);

    expect(screen.getByRole("link", { name: "https://web.apps.example.com" })).toBeTruthy();
  });
});
