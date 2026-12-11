// @vitest-environment jsdom

import { cleanup, render, screen } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import ShowVoters from "./ShowVoters";

afterEach(cleanup);

vi.mock("./Modal", () => ({
    default: ({ children }) => <div>{children}</div>,
}));

vi.mock("./Button", () => ({
    default: ({ children, ...props }) => <button {...props}>{children}</button>,
}));

describe("ShowVoters", () => {
    it("uses live voter summaries and hides missing or private identities", () => {
        render(
            <ShowVoters
                votes={["visible-user", "hidden-user", "missing-user"]}
                voterProfiles={{
                    "visible-user": { uid: "visible-user", name: "Alice", votesVisible: true },
                    "hidden-user": { uid: "hidden-user", name: "Sam", votesVisible: false },
                }}
                on_cancel={() => undefined}
            />,
        );

        expect(screen.getByText("Alice")).toBeTruthy();
        expect(screen.queryByText("Sam")).toBeNull();
        expect(screen.getAllByText("No Name Recorded")).toHaveLength(2);
    });
});
