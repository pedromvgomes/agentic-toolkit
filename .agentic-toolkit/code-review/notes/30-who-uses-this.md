agtk is run by its owner alone, who controls every machine and account it runs on. It runs in three places: a session on the owner's machine, a fresh cloud machine the factory starts with no state, and the relay's GitHub Actions workflow. There is no installed base to migrate, and no second person operates it.

The repository is public: anybody can open a pull request or comment on one, and that text is untrusted input wherever agtk reads it.

A failure scenario says which of the three places hits it, and in which step.
