package httpapi

import "libreshelf/web"

func mobileRoute(pattern string) bool { return web.AllowsMobileAPI(pattern) }
