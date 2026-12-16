import { useCallback, useState } from "react";
import { rescheduleMeet } from "../dbtools/polls";
import { getUserFacingErrorMessage } from "../permissions";
import { notifyError } from "../utils/notify";
import { requestLastOrders } from "../utils/lastOrdersApi";
import { useVenueDiscovery } from "./useVenueDiscovery";
import {
  getAllMainVenueOptions,
  getAllRestaurantVenues,
  getDefaultRestaurantTime,
} from "../utils/venueSelection";

function createReschedulingMeetState(meetId, currentVenueId, restaurantId, restaurantTime, venues) {
  return {
    meetId,
    currentVenueId,
    selectedVenueId: currentVenueId || "",
    mainVenueOptions: getAllMainVenueOptions(venues),
    restaurantOptions: getAllRestaurantVenues(venues),
    restaurantId: restaurantId || "",
    restaurantTime: getDefaultRestaurantTime(restaurantId, restaurantTime || ""),
  };
}

export function useRescheduleMeet(venues, canReschedule, refreshVenues = async () => {}) {
  const [reschedulingMeet, setReschedulingMeet] = useState(null);
  const [selectedVenueHasFood, setSelectedVenueHasFood] = useState(false);
  const [foodLookupLoading, setFoodLookupLoading] = useState(false);
  const [foodLookupError, setFoodLookupError] = useState(null);

  const mainVenueDiscovery = useVenueDiscovery({
    enabled: Boolean(reschedulingMeet),
    venueType: "pub",
  });
  const restaurantDiscovery = useVenueDiscovery({
    enabled: Boolean(reschedulingMeet),
    venueType: "restaurant",
  });

  const refreshFoodInformation = useCallback(async (venueId, meetId) => {
    if (!venueId) {
      setSelectedVenueHasFood(false);
      setFoodLookupError(null);
      setFoodLookupLoading(false);
      return;
    }
    setFoodLookupLoading(true);
    setFoodLookupError(null);
    setSelectedVenueHasFood(false);
    try {
      const venue = await requestLastOrders(`api/venues/${encodeURIComponent(venueId)}`, {
        method: "GET",
        allowAnonymous: true,
      });
      setReschedulingMeet((current) => current?.meetId === meetId ? current : current);
      setSelectedVenueHasFood(Boolean(venue?.food));
    } catch (error) {
      setSelectedVenueHasFood(false);
      setFoodLookupError(error instanceof Error ? error.message : "Unable to load current Venue food information.");
    } finally {
      setFoodLookupLoading(false);
    }
  }, []);

  const openRescheduleModal = useCallback((meetId, currentVenueId, restaurantId, restaurantTime) => {
    if (!canReschedule) {
      return;
    }

    setReschedulingMeet(
      createReschedulingMeetState(meetId, currentVenueId, restaurantId, restaurantTime, venues)
    );
    void refreshFoodInformation(currentVenueId, meetId);
  }, [canReschedule, venues, refreshFoodInformation]);

  const setSelectedVenue = useCallback((venueId) => {
    setReschedulingMeet((prev) => {
      if (!prev) {
        return prev;
      }

      if (prev) void refreshFoodInformation(venueId, prev.meetId);
      return {
        ...prev,
        selectedVenueId: venueId,
      };
    });
  }, [refreshFoodInformation]);

  const setRestaurantChoice = useCallback((restaurantId) => {
    setReschedulingMeet((prev) => {
      if (!prev) {
        return prev;
      }

      return {
        ...prev,
        restaurantId,
        restaurantTime: getDefaultRestaurantTime(restaurantId, prev.restaurantTime),
      };
    });
  }, []);

  const setRestaurantTime = useCallback((restaurantTime) => {
    setReschedulingMeet((prev) => {
      if (!prev) {
        return prev;
      }

      return {
        ...prev,
        restaurantTime,
      };
    });
  }, []);

  const cancelReschedule = useCallback(() => {
    setReschedulingMeet(null);
    setFoodLookupError(null);
  }, []);

  const retryFoodLookup = useCallback(() => {
    if (reschedulingMeet?.selectedVenueId) {
      void refreshFoodInformation(reschedulingMeet.selectedVenueId, reschedulingMeet.meetId);
    }
  }, [reschedulingMeet, refreshFoodInformation]);

  const saveReschedule = useCallback(async () => {
    if (!canReschedule || !reschedulingMeet?.meetId || !reschedulingMeet?.selectedVenueId || foodLookupLoading || foodLookupError) {
      return;
    }

    try {
      await rescheduleMeet(
        reschedulingMeet.meetId,
        reschedulingMeet.currentVenueId,
        reschedulingMeet.selectedVenueId,
        reschedulingMeet.restaurantId || undefined,
        reschedulingMeet.restaurantId ? reschedulingMeet.restaurantTime : undefined,
      );
      setReschedulingMeet(null);
      await refreshVenues();
    } catch (error) {
      notifyError(getUserFacingErrorMessage(error, "Unable to reschedule this meet."));
    }
  }, [canReschedule, reschedulingMeet, refreshVenues, foodLookupLoading, foodLookupError]);

  const selectedVenueId = reschedulingMeet?.selectedVenueId || "";

  return {
    reschedulingMeet,
    selectedVenueId,
    selectedVenueHasFood,
    mainVenueOptions: mainVenueDiscovery.options,
    restaurantOptions: restaurantDiscovery.options,
    mainVenueDiscovery,
    restaurantDiscovery,
    foodLookupLoading,
    foodLookupError,
    retryFoodLookup,
    chosenRestaurantId: reschedulingMeet?.restaurantId || "",
    restaurantTime: reschedulingMeet?.restaurantTime || "",
    isRescheduling: Boolean(reschedulingMeet),
    openRescheduleModal,
    setSelectedVenue,
    setRestaurantChoice,
    setRestaurantTime,
    cancelReschedule,
    saveReschedule,
  };
}
