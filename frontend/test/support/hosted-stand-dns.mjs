import dns from "node:dns";

const standHosts = new Set(["client.localhost", "keycloak.localhost"]);
const { lookup } = dns;
const lookupAsync = dns.promises.lookup;
const standAddress = hostname => (standHosts.has(hostname) ? "127.0.0.1" : hostname);

// Playwright API requests use Node's resolver, which may not resolve these
// loopback names on Linux. Keep the request URL and TLS server name unchanged.
dns.lookup = function (hostname, ...args) {
  return lookup(standAddress(hostname), ...args);
};

dns.promises.lookup = function (hostname, options) {
  return lookupAsync(standAddress(hostname), options);
};
