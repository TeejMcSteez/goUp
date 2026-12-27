## Passkey Authentication

- [ ] Define user schema  
- [ ] Setup User database table
- [ ] Implement LoadUser, SaveUser, and implement default user for validation/testing as well as any other methods needed for the implementation (ex: LoadUserByID)
- [ ] Refactor example passkey code from [Golang website](https://pkg.go.dev/github.com/go-webauthn/webauthn/webauthn#example-package-PasskeysRegisterAndLogin) as best possible
- [ ] Decide on configuration choice for auth (command line yes with seperate config file or intergrated into services.yaml)
- [ ] Ensure gated server will start and not allow non-passkey enabled users to join
- [ ] Figure out enrollment process, it will be gated to passkeys at the start but if thats the case no one can create a user account. There needs to be a workaround/middleground for starting user accounts then them implementing passkey for auth validating the account for actual use. 
- [ ] Add frontend login screen as well as wrappers for auth if needed to pass along credential information
