add_header X-Content-Type-Options "nosniff" always;
add_header X-Frame-Options "DENY" always;
add_header Referrer-Policy "no-referrer" always;
add_header Permissions-Policy "camera=(), microphone=(), geolocation=()" always;
# Written at container start by docker-entrypoint.sh, because it names the
# identity provider's origin.
include /etc/nginx/csp.inc;
