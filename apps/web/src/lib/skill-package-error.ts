import { ApiErrorCode, getApiErrorCode } from "@/lib/api-error";

// SkillPackageErrorKey maps a catalog failure to the i18n suffix that
// explains it. The API returns a stable code per cause (see api-error.ts), so
// a user who picked the wrong folder is told exactly what to fix instead of
// a generic "failed". The union return type keeps the key typed for t().
//
// Import, upload and refresh share the mapping: refreshing a Git skill can
// fail for the same reasons an import can (the manifest moved, the host is
// unsupported, the archive got too big).
export type SkillPackageErrorKey =
	| "manifestMissing"
	| "manifestInvalid"
	| "tooLarge"
	| "empty"
	| "unsupported"
	| "fetchFailed"
	| "nameReserved"
	| "failed";

export function skillPackageErrorKey(error: unknown): SkillPackageErrorKey {
	switch (getApiErrorCode(error)) {
		case ApiErrorCode.SkillPackageManifestMissing:
			return "manifestMissing";
		case ApiErrorCode.SkillPackageManifestInvalid:
			return "manifestInvalid";
		case ApiErrorCode.SkillPackageTooLarge:
			return "tooLarge";
		case ApiErrorCode.SkillPackageEmpty:
			return "empty";
		case ApiErrorCode.SkillPackageSourceUnsupported:
			return "unsupported";
		case ApiErrorCode.SkillPackageFetchFailed:
			return "fetchFailed";
		case ApiErrorCode.SkillPackageNameReserved:
			return "nameReserved";
		default:
			return "failed";
	}
}
