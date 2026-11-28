# A minimal preview application: serves a version file and whatever is stored
# in its data volume.
FROM busybox:1.38.0@sha256:a46257e06c82ad85242d0d38077d0a52d9896389ca60a1a59d3463db586e5fa4
ARG VERSION
RUN mkdir -p /www/data && echo "$VERSION" > /www/version.txt
CMD ["httpd", "-f", "-v", "-p", "8080", "-h", "/www"]
