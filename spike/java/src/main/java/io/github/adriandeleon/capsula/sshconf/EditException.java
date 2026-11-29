package io.github.adriandeleon.capsula.sshconf;

/** An edit Capsula declines to make. The file is unchanged when this is thrown. */
public final class EditException extends Exception {
    private static final long serialVersionUID = 1L;

    public EditException(String message) {
        super(message);
    }
}
