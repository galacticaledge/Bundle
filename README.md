# Bundle
A packaging system for GNU/Linux that mimics the MacOS app package style.

## How it works
Apps packaged in this are called 'bundles', which is a folder with the `.app` extension that is typically structured like this:

```
App
|
└─── usr
|    |
|    └─── bin
|    |    |
|    |    └─── Application executable
|    |
|    └─── lib
|    |    |
|    |    └─── Application libraries
|    |
|    └─── share
|         |
|         └─── bundle
|         |    |
|         |    └─── dependencies.json
|         |    
|         └─── icons
|    
└─── home (Only appears in bundles with bwrap isolation enabled)
|    |
|    └─── user
|
└─── AppRun (entrypoint)
```

The program, `bundle-runner` (Bundle/Bundle-Runner) is the thin loader that looks up the entry point in a bundle and runs it.

## Building a bundle
To build a bundle, run `bundle-maker` in the following format:

`builder-builder build [path to binary] --name [name] --icon [path to icon] (optional) --isolate (optional) --copy-dir [path to directory] (optional)`

`--isolate` will use bwrap to run the application in its own namespace. It is good for applications that benefit from isolation.

The bundler will scan the program's dependencies and bundle them to enable near-universal compatibility

## Running bundles
To run a bundle, currently you will need to run the following:

`bundle-runner [path to the .app bundle]`

## Things that need to be implemented
- Support for script-based launchers
- Specialized directory for users to place `.app` bundles
- Daemon that automatically adds desktop entries for `.app` bundles
- Expand compatibility to GTK apps (currently, only Qt apps get additional support)
- Installer scripts that integrate with the aforementioned daemon
- File association
