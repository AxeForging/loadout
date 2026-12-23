import { useEffect } from "react";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { api } from "../api";

/** Everybody who shows a check of the repos shares this one. */
export const sourcesCheck = {
  queryKey: ["sources-check"],
  queryFn: api.sourcesCheck,
  staleTime: 60_000,
  retry: false,
};

export const sourcesNews = { queryKey: ["sources-news"], queryFn: api.sourcesNews };

/**
 * What is new in the repos you follow, from the last check. When that is older
 * than a day and the switch is on, one check runs behind the page; if it
 * fails, nobody is bothered.
 */
export function useSourcesNews() {
  const queryClient = useQueryClient();
  const news = useQuery(sourcesNews);
  const check = useQuery({ ...sourcesCheck, enabled: news.data?.due === true && news.data.byItself });
  const settled = check.dataUpdatedAt + check.errorUpdatedAt;
  useEffect(() => {
    if (settled > 0) void queryClient.invalidateQueries({ queryKey: sourcesNews.queryKey });
  }, [settled, queryClient]);
  return news.data;
}
