// @vitest-environment jsdom

import { render, screen } from "@testing-library/react";
import { vi, describe, expect, it } from "vitest";

vi.mock("react-router-dom", () => ({ Outlet: () => <div>Current page</div> }));
vi.mock("./MainNavigation", () => ({ default: () => <nav>Navigation</nav> }));
vi.mock("../UI/ToastCenter", () => ({ default: () => null }));
vi.mock("../UI/PwaInstallBanner", () => ({ default: () => null }));
vi.mock("../UI/PwaUpdateBanner", () => ({ default: () => null }));
vi.mock("../UI/OfflineBanner", () => ({ default: () => null }));

import RootLayout from "./RootLayout";

describe("RootLayout connection recovery", () => {
    it("keeps the routed page visible and shows permission recovery quietly", () => {
        render(<RootLayout connectionStatus="Permission updates are temporarily unavailable." />);

        expect(screen.getByText("Current page")).toBeTruthy();
        expect(screen.getByText("Navigation")).toBeTruthy();
        expect(screen.getByRole("status")).toHaveTextContent("Permission updates are temporarily unavailable.");
        expect(screen.queryByText("Database Error")).not.toBeInTheDocument();
    });
});
