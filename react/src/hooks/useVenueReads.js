import { useCallback, useEffect, useRef, useState } from "react";
import { requestLastOrders } from "../utils/lastOrdersApi";
import { normalizeVenue } from "../utils/venueModel";

export function useVenueReads(referencedIds = []) {
  const controllerRef = useRef(null);
  const cacheRef = useRef(new Map());
  const [state, setState] = useState({
    venues: {},
    isLoading: false,
    isStale: false,
    errorMessage: null,
  });

  const stableIds = [...new Set(referencedIds.filter((id) => typeof id === "string" && id))].sort();
  const referenceKey = stableIds.join("\u001f");

  const refresh = useCallback(async (force = false) => {
    const controller = new AbortController();
    controllerRef.current?.abort();
    controllerRef.current = controller;

    if (stableIds.length === 0) {
      setState({ venues: Object.fromEntries(cacheRef.current), isLoading: false, isStale: false, errorMessage: null });
      return;
    }

    const missingIds = force
      ? stableIds
      : stableIds.filter((id) => !cacheRef.current.has(id));
    if (missingIds.length === 0) {
      setState({ venues: Object.fromEntries(cacheRef.current), isLoading: false, isStale: false, errorMessage: null });
      return;
    }

    setState((current) => ({ ...current, isLoading: true, errorMessage: null }));
    const failures = [];

    await Promise.all(missingIds.map(async (id) => {
      try {
        const venue = await requestLastOrders(`api/venues/${encodeURIComponent(id)}`, {
          method: "GET",
          allowAnonymous: true,
          signal: controller.signal,
        });
        if (!venue || typeof venue.id !== "string" || venue.id !== id) {
          failures.push({ id, message: "Last Orders returned an invalid Venue response." });
          return;
        }
        const normalized = normalizeVenue(venue);
        if (!normalized) {
          failures.push({ id, message: "Last Orders returned an invalid Venue response." });
          return;
        }
        cacheRef.current.set(id, normalized);
      } catch (error) {
        failures.push({ id, message: error instanceof Error ? error.message : "Unable to load Venue details." });
      }
    }));

    if (controllerRef.current !== controller || controller.signal.aborted) return;
    setState({
      venues: Object.fromEntries(cacheRef.current),
      isLoading: false,
      isStale: failures.length > 0,
      errorMessage: failures.length === 1
        ? `${failures[0].message} Venue ${failures[0].id} could not be loaded.`
        : failures.length > 1
          ? `${failures.length} Venue lookups failed. Retry to load them again.`
          : null,
    });
  }, [referenceKey]);

  useEffect(() => {
    refresh(false);
    return () => {
      controllerRef.current?.abort();
      controllerRef.current = null;
    };
  }, [refresh]);

  const retry = useCallback(async () => refresh(true), [refresh]);

  return { ...state, retry, refresh };
}
