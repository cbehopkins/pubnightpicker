// @ts-check

import { useCallback, useEffect, useState } from "react";
import { useSearchParams } from "react-router-dom";
import { usePastMeets } from "./useMeets";
import { MeetData } from "../utils/meetSorting";

const emptyMeetData = new MeetData({});

/**
 * @param {string | null} groupId
 */
export function usePastMeetNavigation(groupId) {
  const [searchParams, setSearchParams] = useSearchParams();
  const [cursorGroupId, setCursorGroupId] = useState(groupId);
  const groupChanged = cursorGroupId !== groupId;
  const pageSizeParam = Number(searchParams.get("pastPageSize"));
  const pageSize = [5, 10, 20].includes(pageSizeParam) ? pageSizeParam : 5;
  const cursorTrail = (searchParams.get("pastCursorTrail") || "")
    .split(",")
    .filter(Boolean);
  const currentCursor = groupChanged ? null : cursorTrail[cursorTrail.length - 1] || null;

  const {
    meetData: pageMeetData,
    hasNextPage: pageHasNext,
    nextCursor: pageNextCursor,
    isLoading: pageIsLoading,
    errorMessage: pageErrorMessage,
    errorCode,
    retry,
  } = usePastMeets(groupId, pageSize, currentCursor);

  const isLoading = groupChanged || pageIsLoading;
  const hasNextPage = !groupChanged && pageHasNext;
  const hasPreviousPage = !groupChanged && cursorTrail.length > 0;

  const writePaginationParams = useCallback(
    (nextPageSize, nextCursorTrail) => {
      const nextParams = new URLSearchParams(searchParams);
      nextParams.set("pastPageSize", String(nextPageSize));
      if (nextCursorTrail.length > 0) {
        nextParams.set("pastCursorTrail", nextCursorTrail.join(","));
      } else {
        nextParams.delete("pastCursorTrail");
      }
      setSearchParams(nextParams);
    },
    [searchParams, setSearchParams]
  );

  useEffect(() => {
    if (!groupChanged) return;
    if (cursorTrail.length > 0) writePaginationParams(pageSize, []);
    if (!pageIsLoading) setCursorGroupId(groupId);
  }, [groupChanged, groupId, pageSize, pageIsLoading, cursorTrail.length, writePaginationParams]);

  useEffect(() => {
    if (errorCode !== "invalid_cursor" || cursorTrail.length === 0) return;
    writePaginationParams(pageSize, []);
  }, [errorCode, cursorTrail.length, pageSize, writePaginationParams]);

  const setPageSize = useCallback(
    (nextPageSize) => writePaginationParams(nextPageSize, []),
    [writePaginationParams]
  );

  const goToOlderPage = useCallback(() => {
    if (!hasNextPage || !pageNextCursor || isLoading) return;
    writePaginationParams(pageSize, [...cursorTrail, pageNextCursor]);
  }, [hasNextPage, pageNextCursor, isLoading, writePaginationParams, pageSize, cursorTrail]);

  const goToNewerPage = useCallback(() => {
    if (!hasPreviousPage || isLoading) return;
    writePaginationParams(pageSize, cursorTrail.slice(0, -1));
  }, [hasPreviousPage, isLoading, writePaginationParams, pageSize, cursorTrail]);

  return {
    meetData: groupChanged ? emptyMeetData : pageMeetData,
    pageNumber: groupChanged ? 1 : cursorTrail.length + 1,
    pageSize,
    hasNextPage,
    hasPreviousPage,
    isLoading,
    errorMessage: groupChanged ? null : pageErrorMessage,
    retry,
    setPageSize,
    goToOlderPage,
    goToNewerPage,
  };
}