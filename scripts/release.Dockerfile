# Build with the extracted candidate directory as context. Supply a Linux
# runtime image for the target architecture, with CA roots and zone data.
ARG RUNTIME_IMAGE
FROM ${RUNTIME_IMAGE}
COPY --chmod=0755 pressprout /usr/local/bin/pressprout
ENTRYPOINT ["/usr/local/bin/pressprout"]
CMD ["serve"]
