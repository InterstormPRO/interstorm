FROM alpine:3.21
RUN apk add --no-cache libreoffice-writer libreoffice-calc libreoffice-impress font-dejavu font-liberation
RUN adduser -S app
USER app
WORKDIR /work
