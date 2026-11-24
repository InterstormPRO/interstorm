import { useInfiniteQuery } from "@tanstack/react-query";
import { useEffect, useMemo } from "react";
import {
	type Project,
	projectsLookupInfiniteQueryOptions,
} from "@/lib/project-api";

/** Complete project id -> project lookup for cross-project home widgets. */
export function useProjectsLookup() {
	const {
		data,
		fetchNextPage,
		hasNextPage,
		isFetchingNextPage,
		isFetchNextPageError,
	} = useInfiniteQuery(projectsLookupInfiniteQueryOptions());

	// Keep this separate from the browsable project list's cache entry so
	// draining the lookup never exhausts the home grid's or sidebar's paging.
	useEffect(() => {
		if (hasNextPage && !isFetchingNextPage && !isFetchNextPageError) {
			void fetchNextPage();
		}
	}, [hasNextPage, isFetchingNextPage, isFetchNextPageError, fetchNextPage]);

	const projectsById = useMemo(
		() =>
			new Map<string, Project>(
				(data?.pages.flatMap((page) => page.items) ?? []).map((project) => [
					project.id,
					project,
				]),
			),
		[data],
	);

	return { projectsById };
}
