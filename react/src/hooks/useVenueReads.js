import { useCallback, useEffect, useRef, useState } from "react";
import { requestLastOrders } from "../utils/lastOrdersApi";
import { normalizeVenue } from "../utils/venueModel";

export function useVenueReads() {
  const controllerRef = useRef(null);
  const hasSnapshotRef = useRef(false);
  const [state, setState] = useState({
    venues: {},
    isLoading: true,
    isStale: false,
    errorMessage: null,
  });

  const refresh = useCallback(async () => {
    controllerRef.current?.abort();
    const controller = new AbortController();
    controllerRef.current = controller;
    setState((current) => ({
      ...current,
      isLoading: true,
      isStale: hasSnapshotRef.current,
      errorMessage: null,
    }));

    try {
      const venues = {};
      let cursor = null;

      do {
        const query = { limit: "100", ...(cursor ? { cursor } : {}) };
        const page = await requestLastOrders("api/venues", {
          method: "GET",
          allowAnonymous: true,
          query,
          signal: controller.signal,
        });

        if (!page || !Array.isArray(page.venues) ||
          !(page.next_cursor === null || (typeof page.next_cursor === "string" && page.next_cursor.length > 0))) {
          throw new Error("Last Orders returned an invalid Venue list.");
        }

        for (const venue of page.venues) {
          if (!venue || typeof venue.id !== "string" || !venue.id || Object.hasOwn(venues, venue.id)) {
            throw new Error("Last Orders returned an invalid Venue list.");
          }
          const normalized = normalizeVenue(venue);
          if (!normalized) {
            throw new Error("Last Orders returned an invalid Venue list.");
          }
          venues[venue.id] = normalized;
        }

        cursor = page.next_cursor;
      } while (cursor);

      if (controllerRef.current !== controller || controller.signal.aborted) return;
      hasSnapshotRef.current = true;
      setState({ venues, isLoading: false, isStale: false, errorMessage: null });
    } catch (error) {
      if (controllerRef.current !== controller || controller.signal.aborted) return;
      setState((current) => ({
        ...current,
        isLoading: false,
        isStale: hasSnapshotRef.current,
        errorMessage: error instanceof Error ? error.message : "Unable to load Venues.",
      }));
    }
  }, []);

  useEffect(() => {
    refresh();
    return () => {
      controllerRef.current?.abort();
      controllerRef.current = null;
    };
  }, [refresh]);

  return {
    ...state,
    retry: refresh,
    refresh,
  };
}
