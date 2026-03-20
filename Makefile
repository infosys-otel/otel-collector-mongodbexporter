include ./Makefile.Common

GO_COMPAT_VERSION=$(shell grep '^go ' go.mod | awk '{print $$2}')
