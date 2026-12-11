import { assertCurrentUserPermission, PERMISSIONS } from "../permissions";
import { requestLastOrders } from "../utils/lastOrdersApi";

export async function deleteMeet(meetId) {
    assertCurrentUserPermission(PERMISSIONS.canCreatePoll, "deleting a poll");
    await requestLastOrders(`api/meet/${encodeURIComponent(meetId)}`, {
        method: "DELETE",
    });
}

export async function rescheduleMeet(meetId, currentVenueId, nextVenueId, restaurantId, restaurantTime) {
    assertCurrentUserPermission(PERMISSIONS.canCompletePoll, "rescheduling a poll");
    await requestLastOrders(`api/meet/${encodeURIComponent(meetId)}/reschedule`, {
        method: "POST",
        body: {
            ...(nextVenueId ? { venue_id: nextVenueId } : {}),
            ...(restaurantId ? { restaurant_id: restaurantId, restaurant_time: restaurantTime } : { restaurant_id: null }),
        },
    });
}

export async function addVenueToMeet(selectedVenueId, meetId) {
    if (!selectedVenueId) {
        return;
    }
    assertCurrentUserPermission(PERMISSIONS.canAddPubToPoll, "adding a venue to a poll");
    await requestLastOrders(`api/meet/${encodeURIComponent(meetId)}/candidates/${encodeURIComponent(selectedVenueId)}`, {
        method: "PUT",
    });
}

export async function autopopulateMeet(meetId) {
    assertCurrentUserPermission(PERMISSIONS.canAddPubToPoll, "autopopulating a poll");
    return requestLastOrders(`api/meet/${encodeURIComponent(meetId)}/autopopulate`, { method: "POST" });
}

export async function fetchOpenMeets(groupId, signal) {
    if (typeof groupId !== "string" || groupId.length === 0) {
        return [];
    }
    const payload = await requestLastOrders(`api/meets/${encodeURIComponent(groupId)}/open`, {
        method: "GET",
        ...(signal ? { signal } : {}),
    });
    if (!payload || typeof payload.cursor !== "string" || payload.cursor.length === 0 || !Array.isArray(payload.meets)) {
        throw new Error("Last Orders returned an invalid open-Meets snapshot.");
    }
    const meets = payload.meets.map((meet) => {
        if (!meet || typeof meet.id !== "string" || typeof meet.date !== "string") {
            throw new Error("Last Orders returned an invalid open-Meet record.");
        }
        return [meet.id, { date: meet.date }];
    });
    return meets.sort(([meetIdA, meetA], [meetIdB, meetB]) => meetA.date.localeCompare(meetB.date) || meetIdA.localeCompare(meetIdB));
}

export async function previewMeetCandidatePools(meetId, signal) {
    return requestLastOrders(`api/meet/${encodeURIComponent(meetId)}/candidate-pool-preview`, {
        method: "GET",
        ...(signal ? { signal } : {}),
    });
}

export async function removeVenueFromMeet(meetId, venueId) {
    assertCurrentUserPermission(PERMISSIONS.canAddPubToPoll, "deleting a venue from a poll");
    await requestLastOrders(`api/meet/${encodeURIComponent(meetId)}/candidates/${encodeURIComponent(venueId)}`, {
        method: "DELETE",
    });
}

export async function completeMeetVoting(selectedVenueId, meetId, pollDate, restaurantId, restaurantTime) {
    assertCurrentUserPermission(PERMISSIONS.canCompletePoll, "completing a poll");
    await requestLastOrders(`api/meet/${encodeURIComponent(meetId)}/complete`, {
        method: "POST",
        body: {
            venue_id: selectedVenueId,
            ...(restaurantId ? { restaurant_id: restaurantId, restaurant_time: restaurantTime } : {}),
        },
    });
};
