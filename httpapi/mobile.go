package httpapi

import "libreshelf/web"

func mobileRoute(pattern string) bool {
	switch pattern {
	case audiobookFolderRoute, bookMetadataRoute, sourceINPXRoute, sourceINPXSettingRoute, sourceINPXDownloadRoute, sourceINPXEnrichRoute, sourceINPXCancelRoute, sourceComicAliasesRoute, sourceComicScanRoute:
		return true
	default:
		return web.AllowsMobileAPI(pattern)
	}
}
