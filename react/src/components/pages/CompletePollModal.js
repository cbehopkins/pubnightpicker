// @ts-check

import { useCallback, useEffect } from "react";
import VenueAssignmentModal from "./VenueAssignmentModal";
import useBackendPing from "../../hooks/useBackendPing";

/** @typedef {{ id: string, name: string }} VenueOption */

/**
 * @param {{
 *  timeoutMs?: number,
 *  venueName: string,
 *  venueHasFood: boolean,
 *  availableRestaurants: VenueOption[],
 *  restaurantSource: "poll" | "system",
  restaurantDiscovery?: { nextCursor: string | null, isLoading: boolean, errorMessage: string | null, loadMore: () => void, retry: () => void },
  foodLookupLoading?: boolean,
  foodLookupError?: string | null,
  retryFoodLookup?: () => void,
 *  chosenRestaurantId: string,
 *  restaurantTime: string,
 *  onRestaurantChange: (restaurantId: string) => void,
 *  onRestaurantTimeChange: (value: string) => void,
 *  onConfirm: () => void,
 *  onCancel: () => void,
 * }} props
 */
function CompletePollModal({
  timeoutMs = 10000,
  venueName,
  venueHasFood,
  availableRestaurants,
  restaurantSource,
  restaurantDiscovery,
  foodLookupLoading = false,
  foodLookupError = null,
  retryFoodLookup = () => {},
  chosenRestaurantId,
  restaurantTime,
  onRestaurantChange,
  onRestaurantTimeChange,
  onConfirm,
  onCancel,
}) {
  const { status, runPing } = useBackendPing(timeoutMs);

  useEffect(() => {
    if (status === "idle") {
      void runPing();
    }
  }, [runPing, status]);

  const badgeClassName =
    status === "ok"
      ? "bg-success"
      : status === "checking"
        ? "bg-warning text-dark"
        : status === "idle"
          ? "bg-secondary"
          : "bg-danger";

  const statusLabel =
    status === "ok"
      ? "Last Orders API: Connected"
      : status === "checking"
        ? "Last Orders API: Checking..."
        : status === "timeout"
          ? "Last Orders API: Timeout"
          : status === "error"
            ? "Last Orders API: Error"
            : status === "idle"
              ? "Last Orders API: Not Checked"
              : "Last Orders API: Error";

  const isPingPending = status === "idle" || status === "checking";
  const isPingSuccessful = status === "ok";
  const statusRole = isPingPending || isPingSuccessful ? "status" : "alert";

  const handleConfirm = useCallback(async () => {
    if (isPingPending) return;

    if (!isPingSuccessful) {
      const proceed = window.confirm(
        "The Last Orders API connectivity check did not succeed. This check does not report whether Meet notifications were processed. Continue completing this Meet?"
      );
      if (!proceed) {
        return;
      }
    }

    if (!venueHasFood && !chosenRestaurantId) {
      const proceedWithoutFoodPlan = window.confirm(
        "This venue does not serve food and no restaurant is selected. Do you want to complete this poll without a food plan?"
      );
      if (!proceedWithoutFoodPlan) {
        return;
      }
    }

    await onConfirm();
  }, [chosenRestaurantId, isPingPending, isPingSuccessful, onConfirm, venueHasFood]);

  const restaurantSectionLabel =
    restaurantSource === "poll"
      ? "Restaurant from this poll"
      : "Add a restaurant to this event";

  return (
    <VenueAssignmentModal
      title="Complete Poll"
      subtitle="Confirm the venue and food plan. The Last Orders API check confirms connectivity only; it does not confirm whether Meet notifications were processed."
      mainVenueLabel="Selected venue"
      mainVenueName={venueName}
      onMainVenueChange={() => { }}
      mainVenueHelpText="This is the venue that will be stored as the event destination."
      infoNote={venueHasFood ? "This venue serves food - no separate restaurant needed." : undefined}
      showRestaurantSection={!venueHasFood}
      restaurantLabel={restaurantSectionLabel}
      restaurantOptions={availableRestaurants}
      restaurantHelpText="Choose a restaurant if the group is eating separately. Leave this as No restaurant to skip it."
      restaurantLoadError={restaurantDiscovery?.errorMessage || null}
      onRestaurantRetry={restaurantDiscovery?.retry}
      onRestaurantLoadMore={restaurantDiscovery?.loadMore}
      restaurantLoading={restaurantDiscovery?.isLoading || false}
      hasMoreRestaurants={Boolean(restaurantDiscovery?.nextCursor)}
      chosenRestaurantId={chosenRestaurantId}
      restaurantTime={restaurantTime}
      timeHelpText="Defaults to 18:30, but you can adjust it before confirming."
      footerNote="Saving without a restaurant leaves the completed poll without restaurant details."
      statusNode={foodLookupLoading ? <span className="badge bg-secondary" role="status">Checking current Venue food information...</span> : foodLookupError ? <span className="badge bg-danger" role="alert">Food information unavailable</span> : undefined}
      footerStatusNode={<div className="d-flex flex-column align-items-end gap-1"><span role={statusRole} className={`badge ${badgeClassName}`}>{statusLabel}</span>{foodLookupError && <button type="button" className="btn btn-outline-secondary btn-sm" onClick={retryFoodLookup}>Retry food information</button>}</div>}
      confirmDisabled={isPingPending || foodLookupLoading || Boolean(foodLookupError)}
      onRestaurantChange={onRestaurantChange}
      onRestaurantTimeChange={onRestaurantTimeChange}
      onConfirm={handleConfirm}
      onCancel={onCancel}
    />
  );
}

export default CompletePollModal;
