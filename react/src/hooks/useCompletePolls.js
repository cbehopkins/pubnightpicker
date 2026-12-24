import { useState, useCallback } from "react";
import { completeMeetVoting } from "../dbtools/polls";
import { getUserFacingErrorMessage } from "../permissions";
import { notifyError } from "../utils/notify";
import { useVenueDiscovery } from "./useVenueDiscovery";
import { useVenueFoodStatus } from "./useVenueFoodStatus";
import {
  createCompletingPollState,
  getDefaultRestaurantTime,
  getRestaurantIdForCompletion,
} from "../utils/venueSelection";

/**
 * Hook that manages the poll completion workflow
 * Handles: initiating completion, collecting restaurant choice, final completion
 * Returns: state for modal display and handlers for user interactions
 */
export function useCompletePolls(meetData, venues, canCompletePoll, refreshVenues = async () => {}) {
  const [completingPoll, setCompletingPoll] = useState(null);
  const foodStatus = useVenueFoodStatus({
    venueId: completingPoll?.key,
    contextId: completingPoll?.poll_id,
    enabled: Boolean(completingPoll),
  });

  const restaurantDiscovery = useVenueDiscovery({
    enabled: Boolean(completingPoll),
    venueType: "restaurant",
  });

  // Handler to initiate poll completion (triggered when user clicks a venue)
  const completeHandler = useCallback(
    (key, venueName, poll_id) => {
      if (!canCompletePoll) {
        return;
      }
      const meet = meetData.meets?.[poll_id];
      const initial = createCompletingPollState(key, venueName, poll_id, meet, venues);
      setCompletingPoll(initial);
    },
    [canCompletePoll, meetData.meets, venues]
  );

  // Extract state from completingPoll for easier access
  const key = completingPoll?.key;
  const venueName = completingPoll?.venueName;
  const poll_id = completingPoll?.poll_id;
  const venueHasFood = foodStatus.venueHasFood;
  const foodLookupLoading = foodStatus.isLoading;
  const foodLookupError = foodStatus.error;
  const restaurantOptions = completingPoll?.restaurantOptions || [];
  const allRestaurantVenues = completingPoll?.allRestaurantVenues || [];
  const chosenRestaurantId = completingPoll?.restaurantId || "";
  const restaurantTime = completingPoll?.restaurantTime || "";
  // When the poll has no restaurants, fall back to all system restaurants
  const availableRestaurants = restaurantOptions.length > 0
    ? restaurantOptions
    : restaurantDiscovery.options.length > 0
      ? restaurantDiscovery.options
      : allRestaurantVenues;
  /** @type {"poll" | "system"} */
  const restaurantSource = restaurantOptions.length > 0 ? "poll" : "system";

  // Handler to actually complete the poll (after modal confirmation)
  const completeThePoll = useCallback(
    async () => {
      if (!canCompletePoll) {
        return;
      }

      if (!key || !poll_id || foodLookupLoading || foodLookupError) {
        return;
      }

      const restaurantToPersist = getRestaurantIdForCompletion(completingPoll);
      const restaurantTimeToPersist = restaurantToPersist ? restaurantTime : undefined;
      const pollDate = meetData.meets?.[poll_id]?.date;

      try {
        await completeMeetVoting(
          key,
          poll_id,
          pollDate,
          restaurantToPersist,
          restaurantTimeToPersist
        );
        setCompletingPoll(null);
        await refreshVenues();
      } catch (error) {
        notifyError(getUserFacingErrorMessage(error, "Unable to complete this poll."));
      }
    },
    [
      key,
      poll_id,
      canCompletePoll,
      completingPoll,
      restaurantTime,
      meetData.meets,
      refreshVenues,
      foodLookupLoading,
      foodLookupError,
    ]
  );

  // Handler to update restaurant choice in modal
  const setRestaurantChoice = useCallback((restaurantId) => {
    setCompletingPoll((prev) => {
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

  // Handler to update restaurant time in modal
  const setRestaurantTime = useCallback((timeValue) => {
    setCompletingPoll((prev) => {
      if (!prev) {
        return prev;
      }
      return {
        ...prev,
        restaurantTime: timeValue,
      };
    });
  }, []);

  // Handler to cancel completion flow
  const cancelCompletion = useCallback(() => {
    setCompletingPoll(null);
  }, []);

  return {
    // State for modal display
    completingPoll,
    completingPollId: poll_id,
    venueName,
    venueHasFood,
    availableRestaurants,
    restaurantSource,
    chosenRestaurantId,
    restaurantTime,
    restaurantDiscovery,
    foodLookupLoading,
    foodLookupError,
    retryFoodLookup: foodStatus.retry,
    isCompletingPollBusy: Boolean(completingPoll),
    // Handlers
    completeHandler,
    completeThePoll,
    setRestaurantChoice,
    setRestaurantTime,
    cancelCompletion,
  };
}
