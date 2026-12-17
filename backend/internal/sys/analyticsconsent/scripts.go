package analyticsconsent

import (
	"encoding/json"
	"fmt"
	"net/url"
	"strings"
)

// KnownMetrikaCookies are the accessible cookie names the core clears when no
// current grant exists. Cookies on Yandex's own domains are not accessible to
// the site and cannot be removed by it.
var KnownMetrikaCookies = []string{
	"_ym_uid",
	"_ym_d",
	"_ym_isad",
	"_ym_visorc",
	"_ym_hostIndex",
	"_ym_metrika_enabled",
	"_ym_retryReqs",
}

// sensitiveExactRoutes are hosted SPA routes that are sensitive only at the
// exact path (the root is the sign-in screen). sensitivePrefixRoutes cover the
// rest of the fixed list in code and tests. Keep in sync with
// frontend/lib/analytics/index.ts.
var sensitiveExactRoutes = []string{"/"}
var sensitivePrefixRoutes = []string{
	"/forgot-password",
	"/reset-password",
	"/consent",
	"/personal-data-consent",
	"/profile",
	"/collection/members",
	"/collection/invites",
	"/auth",
	"/api",
	"/ws",
	"/swagger",
	"/maintenance",
	"/healthz",
	"/readyz",
}

func isWithinPath(pathname, prefix string) bool {
	return pathname == prefix || strings.HasPrefix(pathname, prefix+"/")
}

// IsSensitiveRoute reports whether the SPA route must never load the Metrika
// tag or send hits. The list is fixed in code and covered by tests.
func IsSensitiveRoute(pathname string) bool {
	clean := NormalizePath(pathname)
	for _, exact := range sensitiveExactRoutes {
		if clean == exact {
			return true
		}
	}
	for _, prefix := range sensitivePrefixRoutes {
		if isWithinPath(clean, prefix) {
			return true
		}
	}
	return false
}

// NormalizePath removes query, hash, emails and dynamic identifiers from a
// path before it leaves the page for the analytics provider.
func NormalizePath(value string) string {
	pathname := value
	if strings.HasPrefix(strings.ToLower(value), "http://") || strings.HasPrefix(strings.ToLower(value), "https://") {
		if parsed, err := url.Parse(value); err == nil {
			pathname = parsed.Path
		}
	}
	if index := strings.IndexAny(pathname, "?#"); index >= 0 {
		pathname = pathname[:index]
	}
	if pathname == "" {
		pathname = "/"
	}
	if !strings.HasPrefix(pathname, "/") {
		pathname = "/" + pathname
	}
	segments := strings.Split(pathname, "/")
	for index, segment := range segments {
		if segment == "" {
			continue
		}
		decoded, err := url.PathUnescape(segment)
		if err != nil {
			decoded = segment
		}
		switch {
		case strings.Contains(decoded, "@"):
			segments[index] = ":email"
		case uuidPattern.MatchString(decoded), isDecimal(decoded), isLongHex(decoded):
			segments[index] = ":id"
		default:
			segments[index] = strings.Map(func(r rune) rune {
				if r < 0x20 || r == 0x7f {
					return -1
				}
				return r
			}, decoded)
		}
	}
	result := strings.Join(segments, "/")
	if result == "" {
		return "/"
	}
	return result
}

func isDecimal(value string) bool {
	if value == "" {
		return false
	}
	for _, char := range value {
		if char < '0' || char > '9' {
			return false
		}
	}
	return true
}

func isLongHex(value string) bool {
	if len(value) < 16 {
		return false
	}
	for _, char := range value {
		if !((char >= '0' && char <= '9') || (char >= 'a' && char <= 'f') || (char >= 'A' && char <= 'F')) {
			return false
		}
	}
	return true
}

// MetrikaInitScript returns the inline tag connection point emitted only for
// a confirmed grant of the current revision on a non-sensitive route. It
// loads tag.js, disables Webvisor and never emits a noscript pixel, UserID,
// visitor parameters or ecommerce.
func MetrikaInitScript(counterID int64, revisionID, initialPath string) string {
	safeID := ParseCounterID(fmt.Sprintf("%d", counterID))
	if safeID == 0 {
		return ""
	}
	revision := "null"
	if IsIdentifier(revisionID) {
		encoded, _ := json.Marshal(revisionID)
		revision = string(encoded)
	}
	encodedPath, _ := json.Marshal(NormalizePath(initialPath))
	pathValue := string(encodedPath)
	return fmt.Sprintf(`(function(m,e,t,r,i,k,a){m[i]=m[i]||function(){(m[i].a=m[i].a||[]).push(arguments)};m[i].l=1*new Date();for(var j=0;j<e.scripts.length;j++){if(e.scripts[j].src===r){return}}k=e.createElement(t);a=e.getElementsByTagName(t)[0];k.async=1;k.src=r;a.parentNode.insertBefore(k,a)})(window,document,"script","https://mc.yandex.ru/metrika/tag.js","ym");ym(%d,"init",{defer:true,clickmap:true,trackLinks:true,accurateTrackBounce:true,webvisor:false});ym(%d,"hit",%s);window.__thingatlasAnalytics={loaded:true,counterId:%d,revisionId:%s};document.documentElement.setAttribute("data-analytics","loaded");document.documentElement.setAttribute("data-analytics-counter","%d");`,
		safeID, safeID, pathValue, safeID, revision, safeID)
}

// ClearMetrikaCookies returns Set-Cookie header values that remove accessible
// _ym_* cookies on the host and configured parent domain. Cookies on Yandex's
// own domains are not accessible to the site and cannot be removed here.
func ClearMetrikaCookies(cookieHeader string, secure bool, cookieDomain string, includeKnown bool) []string {
	names := map[string]struct{}{}
	for _, part := range strings.Split(cookieHeader, ";") {
		separator := strings.Index(part, "=")
		if separator == -1 {
			continue
		}
		name := strings.TrimSpace(part[:separator])
		if name != "" && strings.HasPrefix(strings.ToLower(name), "_ym_") {
			names[name] = struct{}{}
		}
	}
	if includeKnown {
		for _, name := range KnownMetrikaCookies {
			names[name] = struct{}{}
		}
	}
	domain := NormalizeCookieDomain(cookieDomain)
	var result []string
	for name := range names {
		targets := []string{""}
		if domain != "" {
			targets = append(targets, domain)
		}
		for _, target := range targets {
			parts := []string{
				name + "=",
				"Path=/",
				"Max-Age=0",
				"Expires=Thu, 01 Jan 1970 00:00:00 GMT",
				"SameSite=Lax",
			}
			if target != "" {
				parts = append(parts, "Domain="+target)
			}
			if secure {
				parts = append(parts, "Secure")
			}
			result = append(result, strings.Join(parts, "; "))
		}
	}
	return result
}
