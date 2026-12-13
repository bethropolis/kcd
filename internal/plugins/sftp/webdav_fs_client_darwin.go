//go:build darwin

package sftp

import "os"

type sftpSessionFileSystemClient struct{ session *sftpSession }

func (c sftpSessionFileSystemClient) Stat(name string) (os.FileInfo, error) {
	client, err := c.session.client()
	if err != nil {
		return nil, err
	}
	return client.Stat(name)
}

func (c sftpSessionFileSystemClient) Lstat(name string) (os.FileInfo, error) {
	client, err := c.session.client()
	if err != nil {
		return nil, err
	}
	return client.Lstat(name)
}

func (c sftpSessionFileSystemClient) ReadDir(name string) ([]os.FileInfo, error) {
	client, err := c.session.client()
	if err != nil {
		return nil, err
	}
	return client.ReadDir(name)
}

func (c sftpSessionFileSystemClient) Open(name string) (remoteFile, error) {
	client, err := c.session.client()
	if err != nil {
		return nil, err
	}
	return client.Open(name)
}

func (c sftpSessionFileSystemClient) OpenFile(name string, flags int) (remoteWriteFile, error) {
	client, err := c.session.client()
	if err != nil {
		return nil, err
	}
	return client.OpenFile(name, flags)
}

func (c sftpSessionFileSystemClient) Mkdir(name string) error {
	client, err := c.session.client()
	if err != nil {
		return err
	}
	return client.Mkdir(name)
}

func (c sftpSessionFileSystemClient) Rename(oldName, newName string) error {
	client, err := c.session.client()
	if err != nil {
		return err
	}
	return client.Rename(oldName, newName)
}

func (c sftpSessionFileSystemClient) PosixRename(oldName, newName string) error {
	client, err := c.session.client()
	if err != nil {
		return err
	}
	return client.PosixRename(oldName, newName)
}

func (c sftpSessionFileSystemClient) Remove(name string) error {
	client, err := c.session.client()
	if err != nil {
		return err
	}
	return client.Remove(name)
}

func (c sftpSessionFileSystemClient) RemoveAll(name string) error {
	client, err := c.session.client()
	if err != nil {
		return err
	}
	return client.RemoveAll(name)
}
