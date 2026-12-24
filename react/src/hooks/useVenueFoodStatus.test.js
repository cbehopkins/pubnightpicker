// @vitest-environment jsdom

import { act, renderHook, waitFor } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { useVenueFoodStatus } from "./useVenueFoodStatus";

const { requestLastOrdersMock } = vi.hoisted(() => ({
  requestLastOrdersMock: vi.fn(),
}));

vi.mock("../utils/lastOrdersApi", () => ({
  requestLastOrders: requestLastOrdersMock,
}));

describe("useVenueFoodStatus", () => {
  beforeEach(() => {
    requestLastOrdersMock.mockReset();
  });

  it("loads current food status for the selected Venue", async () => {
    requestLastOrdersMock.mockResolvedValueOnce({ food: true });
    const { result } = renderHook(() => useVenueFoodStatus({
      venueId: "venue-1",
      contextId: "poll-1",
      enabled: true,
    }));

    await waitFor(() => expect(result.current.venueHasFood).toBe(true));

    expect(requestLastOrdersMock).toHaveBeenCalledWith(
      "api/venues/venue-1",
      expect.objectContaining({ method: "GET", allowAnonymous: true, signal: expect.any(AbortSignal) }),
    );
    expect(result.current.isLoading).toBe(false);
    expect(result.current.error).toBe(null);
  });

  it("exposes lookup failures and retries the selected Venue", async () => {
    requestLastOrdersMock.mockRejectedValueOnce(new Error("Venue food information unavailable."));
    requestLastOrdersMock.mockResolvedValueOnce({ food: true });
    const { result } = renderHook(() => useVenueFoodStatus({
      venueId: "venue-1",
      contextId: "meet-1",
      enabled: true,
    }));

    await waitFor(() => expect(result.current.error).toBe("Venue food information unavailable."));
    expect(result.current.venueHasFood).toBe(false);
    expect(result.current.isLoading).toBe(false);

    act(() => result.current.retry());

    await waitFor(() => expect(result.current.venueHasFood).toBe(true));
    expect(requestLastOrdersMock).toHaveBeenCalledTimes(2);
    expect(result.current.error).toBe(null);
  });

  it("ignores a response from an earlier lookup context", async () => {
    const pendingResponses = [];
    requestLastOrdersMock.mockImplementation(() => new Promise((resolve) => {
      pendingResponses.push(resolve);
    }));
    const { result, rerender } = renderHook(
      ({ contextId }) => useVenueFoodStatus({ venueId: "venue-1", contextId, enabled: true }),
      { initialProps: { contextId: "meet-1" } },
    );

    await waitFor(() => expect(pendingResponses).toHaveLength(1));
    rerender({ contextId: "meet-2" });
    await waitFor(() => expect(pendingResponses).toHaveLength(2));

    await act(async () => pendingResponses[1]({ food: true }));
    await waitFor(() => expect(result.current.venueHasFood).toBe(true));

    await act(async () => pendingResponses[0]({ food: false }));

    expect(result.current.venueHasFood).toBe(true);
    expect(result.current.error).toBe(null);
  });

  it("clears status and skips the request when no Venue is selected", () => {
    const { result } = renderHook(() => useVenueFoodStatus({
      venueId: "",
      contextId: "meet-1",
      enabled: true,
    }));

    expect(requestLastOrdersMock).not.toHaveBeenCalled();
    expect(result.current.venueHasFood).toBe(false);
    expect(result.current.isLoading).toBe(false);
    expect(result.current.error).toBe(null);
  });

  it("clears status and ignores a pending response when the workflow closes", async () => {
    let resolveLookup;
    requestLastOrdersMock.mockImplementation(() => new Promise((resolve) => {
      resolveLookup = resolve;
    }));
    const { result, rerender } = renderHook(
      ({ enabled }) => useVenueFoodStatus({ venueId: "venue-1", contextId: "poll-1", enabled }),
      { initialProps: { enabled: true } },
    );

    await waitFor(() => expect(resolveLookup).toEqual(expect.any(Function)));
    rerender({ enabled: false });

    expect(result.current.venueHasFood).toBe(false);
    expect(result.current.isLoading).toBe(false);
    expect(result.current.error).toBe(null);

    await act(async () => resolveLookup({ food: true }));

    expect(result.current.venueHasFood).toBe(false);
    expect(result.current.error).toBe(null);
  });
});