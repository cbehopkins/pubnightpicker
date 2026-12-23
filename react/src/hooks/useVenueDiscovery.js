import { useCallback, useEffect, useRef, useState } from "react";
import { requestLastOrders } from "../utils/lastOrdersApi";
import { normalizeVenue } from "../utils/venueModel";

const positiveApiParams = {
    parking: "parking",
    food: "food",
    dogFriendly: "dog_friendly",
    beerGarden: "beer_garden",
    outOfTown: "out_of_town",
    banned: "banned",
};

export function useVenueDiscovery({ enabled = false, positiveFilters = {}, negativeFilters = {}, venueType = "all", locationId = "all", excludeIds = [], loadAll = false } = {}) {
    const [options, setOptions] = useState([]);
    const [nextCursor, setNextCursor] = useState(null);
    const [isLoading, setIsLoading] = useState(false);
    const [errorMessage, setErrorMessage] = useState(null);
    const controllerRef = useRef(null);

    const filterKey = JSON.stringify([positiveFilters, negativeFilters, venueType, locationId, excludeIds]);

    const load = useCallback(async (cursor = null, append = false) => {
        controllerRef.current?.abort();
        const controller = new AbortController();
        controllerRef.current = controller;
        setIsLoading(true);
        setErrorMessage(null);

        /** @type {Record<string, string>} */
        const query = { limit: "20" };
        if (venueType !== "all") query.venue_type = venueType;
        if (locationId !== "all") query.location_id = locationId;
        for (const [key, selected] of Object.entries(positiveFilters)) {
            if (selected && positiveApiParams[key]) query[positiveApiParams[key]] = "true";
        }
        for (const [key, selected] of Object.entries(negativeFilters)) {
            if (selected && positiveApiParams[key]) query[positiveApiParams[key]] = "false";
        }

        try {
            let currentCursor = cursor;
            let shouldAppend = append;
            const seenCursors = new Set();
            do {
                const page = await requestLastOrders("api/venues", {
                    method: "GET",
                    allowAnonymous: true,
                    query: { ...query, ...(currentCursor ? { cursor: currentCursor } : {}) },
                    signal: controller.signal,
                });
                if (!page || !Array.isArray(page.venues) ||
                    !(page.next_cursor === null || (typeof page.next_cursor === "string" && page.next_cursor.length > 0)) ||
                    (page.next_cursor && seenCursors.has(page.next_cursor))) {
                    throw new Error("Last Orders returned an invalid Venue page.");
                }

                const loaded = page.venues
                    .filter((venue) => venue && typeof venue.id === "string" && !excludeIds.includes(venue.id))
                    .map((venue) => {
                        const normalized = normalizeVenue(venue);
                        return normalized ? { ...normalized, id: venue.id, name: normalized.name || venue.id } : null;
                    })
                    .filter(Boolean);

                if (controllerRef.current !== controller || controller.signal.aborted) return;
                const appendPage = shouldAppend;
                setOptions((current) => appendPage ? [...current, ...loaded] : loaded);
                setNextCursor(page.next_cursor);
                shouldAppend = true;
                currentCursor = page.next_cursor;
                if (currentCursor) seenCursors.add(currentCursor);
            } while (loadAll && currentCursor);
            setIsLoading(false);
        } catch (error) {
            if (controllerRef.current !== controller || controller.signal.aborted) return;
            setIsLoading(false);
            setErrorMessage(error instanceof Error ? error.message : "Unable to load Venue options.");
        }
    }, [filterKey, loadAll]);

    useEffect(() => {
        if (!enabled) return undefined;
        setOptions([]);
        setNextCursor(null);
        void load(null, false);
        return () => {
            controllerRef.current?.abort();
            controllerRef.current = null;
        };
    }, [enabled, filterKey, load]);

    const loadMore = useCallback(() => {
        if (nextCursor && !isLoading) void load(nextCursor, true);
    }, [nextCursor, isLoading, load]);

    const retry = useCallback(() => {
        void load(null, false);
    }, [load]);

    return { options, nextCursor, isLoading, errorMessage, loadMore, retry };
}
