import { useCallback, useEffect, useState } from "react";
import { requestLastOrders } from "../utils/lastOrdersApi";

const lookupErrorFallback = "Unable to load current Venue food information.";

export function useVenueFoodStatus({ venueId, contextId, enabled }) {
  const [retryCount, setRetryCount] = useState(0);
  const [lookupState, setLookupState] = useState({
    key: null,
    venueHasFood: false,
    isLoading: false,
    error: null,
  });
  const selectedVenueId = typeof venueId === "string" ? venueId : "";
  const lookupEnabled = Boolean(enabled && selectedVenueId);
  const lookupKey = JSON.stringify([lookupEnabled, contextId ?? null, selectedVenueId, retryCount]);

  useEffect(() => {
    if (!lookupEnabled) {
      setLookupState({ key: lookupKey, venueHasFood: false, isLoading: false, error: null });
      return undefined;
    }

    const controller = new AbortController();
    setLookupState({ key: lookupKey, venueHasFood: false, isLoading: true, error: null });

    const loadFoodStatus = async () => {
      try {
        const venue = await requestLastOrders(`api/venues/${encodeURIComponent(selectedVenueId)}`, {
          method: "GET",
          allowAnonymous: true,
          signal: controller.signal,
        });
        if (controller.signal.aborted) return;
        setLookupState({ key: lookupKey, venueHasFood: Boolean(venue?.food), isLoading: false, error: null });
      } catch (error) {
        if (controller.signal.aborted) return;
        setLookupState({
          key: lookupKey,
          venueHasFood: false,
          isLoading: false,
          error: error instanceof Error ? error.message : lookupErrorFallback,
        });
      }
    };

    void loadFoodStatus();
    return () => controller.abort();
  }, [contextId, lookupEnabled, lookupKey, selectedVenueId]);

  const retry = useCallback(() => setRetryCount((current) => current + 1), []);
  const isCurrentLookup = lookupState.key === lookupKey;

  return {
    venueHasFood: isCurrentLookup ? lookupState.venueHasFood : false,
    isLoading: lookupEnabled && (!isCurrentLookup || lookupState.isLoading),
    error: isCurrentLookup ? lookupState.error : null,
    retry,
  };
}