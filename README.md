# `github.com/paketo-buildpacks/libjvm`
`libjvm` is a Go library and helper applications that form the basis for building the different Paketo-style JVM-providing buildpacks.

## Status
The JVM-providing buildpacks are being replaced by a single buildpack, [`paketo-buildpacks/jvm-vendors`][j]. It has its own copy of the code that installs a JRE or JDK and of the launch helpers, such as the memory calculator, and it does not use this library.

Changes to JVM installation or to the launch helpers belong in `jvm-vendors`. Other Java buildpacks still use this library for its JAR manifest and Maven JAR listing helpers.

## Usage
```
go get github.com/paketo-buildpacks/libjvm
```

## License
This library is released under version 2.0 of the [Apache License][a].

[a]: https://www.apache.org/licenses/LICENSE-2.0
[j]: https://github.com/paketo-buildpacks/jvm-vendors

