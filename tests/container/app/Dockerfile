# A minimal preview application: serves a version file and whatever is stored
# in its data volume.
FROM busybox:1.37.0@sha256:a7dbc319b1438115a207e11930dc4bb3e643dcb3ec0bdd694bb36cd8fad289ec
ARG VERSION
RUN mkdir -p /www/data && echo "$VERSION" > /www/version.txt
CMD ["httpd", "-f", "-v", "-p", "8080", "-h", "/www"]
